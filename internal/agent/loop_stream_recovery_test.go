package agent

import (
	"context"
	"fmt"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/bus"
	"github.com/fastclaw-ai/fastclaw/internal/config"
	"github.com/fastclaw-ai/fastclaw/internal/observability"
	"github.com/fastclaw-ai/fastclaw/internal/provider"
)

type streamRecoveryTestProvider struct {
	chatFn       func(call int, messages []provider.Message, toolDefs []provider.Tool) (*provider.Response, error)
	chatStreamFn func(call int, messages []provider.Message, toolDefs []provider.Tool) (*provider.StreamReader, error)
	chatCalls    int
	streamCalls  int
}

func (p *streamRecoveryTestProvider) Chat(_ context.Context, messages []provider.Message, toolDefs []provider.Tool, _ string, _ int, _ float64) (*provider.Response, error) {
	p.chatCalls++
	if p.chatFn == nil {
		return nil, fmt.Errorf("unexpected Chat call %d", p.chatCalls)
	}
	return p.chatFn(p.chatCalls, messages, toolDefs)
}

func (p *streamRecoveryTestProvider) ChatStream(_ context.Context, messages []provider.Message, toolDefs []provider.Tool, _ string, _ int, _ float64) (*provider.StreamReader, error) {
	p.streamCalls++
	if p.chatStreamFn == nil {
		return nil, fmt.Errorf("unexpected ChatStream call %d", p.streamCalls)
	}
	return p.chatStreamFn(p.streamCalls, messages, toolDefs)
}

func newStreamRecoveryTestAgent(t *testing.T, prov provider.Provider) *Agent {
	t.Helper()
	return NewAgent(config.ResolvedAgent{
		ID:        "agent-a",
		UserID:    "owner-user",
		Home:      t.TempDir(),
		Workspace: t.TempDir(),
		Model:     "test/model",
	}, prov, nil, t.TempDir())
}

func singleChunkStream(text string) *provider.StreamReader {
	ch := make(chan provider.StreamChunk, 2)
	go func() {
		ch <- provider.StreamChunk{Content: text}
		ch <- provider.StreamChunk{Done: true}
		close(ch)
	}()
	return provider.NewStreamReader(ch)
}

func providerToInbound(text string) bus.InboundMessage {
	return bus.InboundMessage{
		Channel: "web",
		ChatID:  "chat-1",
		UserID:  "user-1",
		Text:    text,
	}
}

func drainStream(t *testing.T, sr *provider.StreamReader) {
	t.Helper()
	for {
		if _, ok := sr.Next(); !ok {
			break
		}
	}
	if err := sr.Err(); err != nil {
		t.Fatalf("stream err: %v", err)
	}
}

func TestHandleMessageStreamScrubsLeakedDSMLFromFinalAssistant(t *testing.T) {
	prov := &streamRecoveryTestProvider{
		chatFn: func(call int, messages []provider.Message, toolDefs []provider.Tool) (*provider.Response, error) {
			if call != 1 {
				t.Fatalf("unexpected Chat call %d", call)
			}
			return &provider.Response{Content: "plain fallback used only to choose streaming path"}, nil
		},
		chatStreamFn: func(call int, messages []provider.Message, toolDefs []provider.Tool) (*provider.StreamReader, error) {
			if call != 1 {
				t.Fatalf("unexpected ChatStream call %d", call)
			}
			return singleChunkStream(
				`Before tool.` +
					`<DSML><tool_calls><invoke name="exec">` +
					`<parameter name="command" string="true">echo hi</parameter>` +
					`</invoke></tool_calls></DSML>`,
			), nil
		},
	}
	ag := newStreamRecoveryTestAgent(t, prov)

	sr := ag.HandleMessageStream(context.Background(), providerToInbound("hello"))
	drainStream(t, sr)

	sess := ag.sessions.Get("web", "", "chat-1", "")
	msgs := sess.GetMessages()
	if len(msgs) == 0 {
		t.Fatal("no session messages persisted")
	}
	last := msgs[len(msgs)-1]
	if last.Role != "assistant" {
		t.Fatalf("last role = %q, want assistant", last.Role)
	}
	if got := last.Content; got != "Before tool." {
		t.Fatalf("assistant content = %q, want %q", got, "Before tool.")
	}
}

func TestStreamFinalDeliveryAfterCapScrubsLeakedDSMLFromFinalAssistant(t *testing.T) {
	prov := &streamRecoveryTestProvider{
		chatStreamFn: func(call int, messages []provider.Message, toolDefs []provider.Tool) (*provider.StreamReader, error) {
			if call != 1 {
				t.Fatalf("unexpected ChatStream call %d", call)
			}
			return singleChunkStream(
				`Let me summarize.` +
					`<DSML><tool_calls><invoke name="exec">` +
					`<parameter name="command" string="true">echo hi</parameter>` +
					`</invoke></tool_calls></DSML>`,
			), nil
		},
	}
	ag := newStreamRecoveryTestAgent(t, prov)
	ag.maxToolIterations = 1
	sess := ag.sessions.Get("web", "", "chat-1", "")

	_, turnHandle := observability.NewNoopTracer().StartTurn(context.Background(), observability.TurnMeta{})
	sr := ag.streamFinalDeliveryAfterCap(context.Background(), providerToInbound("hello"), nil, sess, 0, ag.memory, turnHandle)
	drainStream(t, sr)

	msgs := sess.GetMessages()
	if len(msgs) == 0 {
		t.Fatal("no session messages persisted")
	}
	last := msgs[len(msgs)-1]
	if last.Role != "assistant" {
		t.Fatalf("last role = %q, want assistant", last.Role)
	}
	if got := last.Content; got != "Let me summarize." {
		t.Fatalf("assistant content = %q, want %q", got, "Let me summarize.")
	}
	if last.Metadata == nil || last.Metadata["iterationCapReached"] != true {
		t.Fatalf("missing iterationCapReached metadata: %#v", last.Metadata)
	}
}
