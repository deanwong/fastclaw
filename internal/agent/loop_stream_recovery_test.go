package agent

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/agent/tools"
	"github.com/fastclaw-ai/fastclaw/internal/bus"
	"github.com/fastclaw-ai/fastclaw/internal/config"
	"github.com/fastclaw-ai/fastclaw/internal/observability"
	"github.com/fastclaw-ai/fastclaw/internal/provider"
	"github.com/fastclaw-ai/fastclaw/internal/session"
	"github.com/fastclaw-ai/fastclaw/internal/store"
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

func newStreamRecoveryTestStore(t *testing.T) *store.DBStore {
	t.Helper()
	db, err := store.NewDBStore("sqlite", "file:"+filepath.Join(t.TempDir(), "events.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	if err := db.Migrate(context.Background()); err != nil {
		t.Fatalf("migrate store: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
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

func emptyDoneStream() *provider.StreamReader {
	ch := make(chan provider.StreamChunk, 1)
	go func() {
		ch <- provider.StreamChunk{Done: true}
		close(ch)
	}()
	return provider.NewStreamReader(ch)
}

func toolCallStream(calls []provider.ToolCall) *provider.StreamReader {
	ch := make(chan provider.StreamChunk, 1)
	go func() {
		ch <- provider.StreamChunk{Done: true, ToolCalls: calls}
		close(ch)
	}()
	return provider.NewStreamReader(ch)
}

func cancelledPartialStream(text string) *provider.StreamReader {
	ch := make(chan provider.StreamChunk, 1)
	reader := provider.NewStreamReader(ch)
	go func() {
		ch <- provider.StreamChunk{Content: text}
		close(ch)
		reader.SetErr(context.Canceled)
	}()
	return reader
}

func lastAssistantMessage(t *testing.T, msgs []provider.Message) provider.Message {
	t.Helper()
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == "assistant" {
			return msgs[i]
		}
	}
	t.Fatal("no assistant message persisted")
	return provider.Message{}
}

func TestStreamUserCancelPersistsPartialOutput(t *testing.T) {
	prov := &streamRecoveryTestProvider{
		chatStreamFn: func(call int, messages []provider.Message, toolDefs []provider.Tool) (*provider.StreamReader, error) {
			if call != 1 {
				t.Fatalf("unexpected ChatStream call %d", call)
			}
			return cancelledPartialStream("partial answer"), nil
		},
	}
	ag := newStreamRecoveryTestAgent(t, prov)
	ag.maxToolIterations = 1
	sess := session.NewManager(t.TempDir()).Get("web", "", "chat-1", "")
	ctx := contextWithTurnOutputBuffer(context.Background(), 1024)
	_, turnHandle := observability.NewNoopTracer().StartTurn(ctx, observability.TurnMeta{})

	result := newTurnRunner(ag).Run(ctx, bus.InboundMessage{Channel: "web", ChatID: "chat-1"}, preparedTurn{
		sess:       sess,
		turnState:  &tools.TurnState{},
		chatterMem: &Memory{},
	}, turnHandle)

	if result.TerminationReason != TurnTerminationReasonUserCancelled {
		t.Fatalf("termination reason = %q, want %q", result.TerminationReason, TurnTerminationReasonUserCancelled)
	}
	last := lastAssistantMessage(t, sess.GetMessages())
	if last.Content != "partial answer" {
		t.Fatalf("last content = %q, want partial answer", last.Content)
	}
	if got := last.Metadata["terminationReason"]; got != string(TurnTerminationReasonUserCancelled) {
		t.Fatalf("termination metadata = %#v, want user_cancelled", got)
	}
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

func collectStreamContent(t *testing.T, sr *provider.StreamReader) string {
	t.Helper()
	var b strings.Builder
	for {
		chunk, ok := sr.Next()
		if !ok {
			break
		}
		b.WriteString(chunk.Content)
		if chunk.Done {
			break
		}
	}
	if err := sr.Err(); err != nil {
		t.Fatalf("stream err: %v", err)
	}
	return b.String()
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

func TestHandleMessageStreamFallsBackWhenFinalStreamHasNoContent(t *testing.T) {
	prov := &streamRecoveryTestProvider{
		chatFn: func(call int, messages []provider.Message, toolDefs []provider.Tool) (*provider.Response, error) {
			if call != 1 {
				t.Fatalf("unexpected Chat call %d", call)
			}
			return &provider.Response{Content: "hello from fallback"}, nil
		},
		chatStreamFn: func(call int, messages []provider.Message, toolDefs []provider.Tool) (*provider.StreamReader, error) {
			if call != 1 {
				t.Fatalf("unexpected ChatStream call %d", call)
			}
			return emptyDoneStream(), nil
		},
	}
	ag := newStreamRecoveryTestAgent(t, prov)

	got := collectStreamContent(t, ag.HandleMessageStream(context.Background(), providerToInbound("hello")))
	if got != "hello from fallback" {
		t.Fatalf("stream content = %q, want fallback", got)
	}

	sess := ag.sessions.Get("web", "", "chat-1", "")
	last := lastAssistantMessage(t, sess.GetMessages())
	if last.Content != "hello from fallback" {
		t.Fatalf("persisted content = %q, want fallback", last.Content)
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
	sr := ag.streamFinalDeliveryAfterCap(context.Background(), providerToInbound("hello"), nil, sess, 0, ag.memory, TurnTerminationReasonIterationCap, turnHandle)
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

func TestStreamFinalDeliveryAfterCapPersistsTerminationEvent(t *testing.T) {
	prov := &streamRecoveryTestProvider{
		chatStreamFn: func(call int, messages []provider.Message, toolDefs []provider.Tool) (*provider.StreamReader, error) {
			if call != 1 {
				t.Fatalf("unexpected ChatStream call %d", call)
			}
			return singleChunkStream("Let me summarize."), nil
		},
	}
	ag := newStreamRecoveryTestAgent(t, prov)
	ag.maxToolIterations = 1
	sess := ag.sessions.Get("web", "", "chat-1", "")
	db := newStreamRecoveryTestStore(t)

	ctx := ContextWithStream(context.Background(), nil, db, nil, "user-1", ag.Name(), sess.SessionKey())
	ctx, turnHandle := observability.NewNoopTracer().StartTurn(ctx, observability.TurnMeta{})
	sr := ag.streamFinalDeliveryAfterCap(ctx, providerToInbound("hello"), nil, sess, 0, ag.memory, TurnTerminationReasonIterationCap, turnHandle)
	drainStream(t, sr)

	msgs := sess.GetMessages()
	if len(msgs) == 0 {
		t.Fatal("no session messages persisted")
	}
	var last provider.Message
	foundAssistant := false
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == "assistant" {
			last = msgs[i]
			foundAssistant = true
			break
		}
	}
	if !foundAssistant {
		t.Fatal("no assistant message persisted")
	}
	if last.Metadata == nil {
		t.Fatal("missing assistant metadata on final message")
	}
	if got := last.Metadata["terminationReason"]; got != "iteration_cap" {
		t.Fatalf("terminationReason = %#v, want iteration_cap", got)
	}

	events, err := db.ListSessionEventsSince(context.Background(), "user-1", ag.Name(), sess.SessionKey(), -1)
	if err != nil {
		t.Fatalf("ListSessionEventsSince: %v", err)
	}
	for _, evt := range events {
		if evt.Type == "turn_terminated" {
			return
		}
	}
	t.Fatalf("turn_terminated event missing: %#v", events)
}

func TestStreamFinalDeliveryAfterCapTimeoutPrefersContextTimeout(t *testing.T) {
	prov := &streamRecoveryTestProvider{
		chatStreamFn: func(call int, messages []provider.Message, toolDefs []provider.Tool) (*provider.StreamReader, error) {
			if call != 1 {
				t.Fatalf("unexpected ChatStream call %d", call)
			}
			return nil, context.DeadlineExceeded
		},
	}
	ag := newStreamRecoveryTestAgent(t, prov)
	ag.maxToolIterations = 1
	sess := ag.sessions.Get("web", "", "chat-1", "")
	db := newStreamRecoveryTestStore(t)
	ctx := ContextWithStream(context.Background(), nil, db, nil, "user-1", ag.Name(), sess.SessionKey())
	ctx, turnHandle := observability.NewNoopTracer().StartTurn(ctx, observability.TurnMeta{})

	sr := ag.streamFinalDeliveryAfterCap(ctx, providerToInbound("hello"), nil, sess, 0, ag.memory, TurnTerminationReasonIterationCap, turnHandle)
	drainStream(t, sr)

	last := lastAssistantMessage(t, sess.GetMessages())
	if last.Metadata == nil {
		t.Fatal("missing assistant metadata on timeout final message")
	}
	if got := last.Metadata["terminationReason"]; got != "context_timeout" {
		t.Fatalf("terminationReason = %#v, want context_timeout", got)
	}

	events, err := db.ListSessionEventsSince(context.Background(), "user-1", ag.Name(), sess.SessionKey(), -1)
	if err != nil {
		t.Fatalf("ListSessionEventsSince: %v", err)
	}
	for _, evt := range events {
		if evt.Type == "turn_terminated" && strings.Contains(string(evt.Data), "context_timeout") {
			return
		}
	}
	t.Fatalf("context_timeout turn_terminated event missing: %#v", events)
}

func TestHandleMessageIterationCapPersistsTerminationEvent(t *testing.T) {
	prov := &streamRecoveryTestProvider{
		chatStreamFn: func(call int, messages []provider.Message, toolDefs []provider.Tool) (*provider.StreamReader, error) {
			switch call {
			case 1:
				return toolCallStream([]provider.ToolCall{{
					ID:   "tc-1",
					Type: "function",
					Function: provider.FunctionCall{
						Name:      "read_file",
						Arguments: `{"path":"missing.txt"}`,
					},
				}}), nil
			case 2:
				return singleChunkStream("Final summary"), nil
			default:
				t.Fatalf("unexpected ChatStream call %d", call)
				return nil, nil
			}

		},
	}
	ag := newStreamRecoveryTestAgent(t, prov)
	ag.maxToolIterations = 1
	sess := ag.sessions.Get("web", "", "chat-1", "")
	db := newStreamRecoveryTestStore(t)
	ctx := ContextWithStream(context.Background(), nil, db, nil, "user-1", ag.Name(), sess.SessionKey())

	out := ag.HandleMessage(ctx, providerToInbound("hello"))
	if out == "" {
		t.Fatal("expected final fallback content")
	}

	msgs := sess.GetMessages()
	if len(msgs) == 0 {
		t.Fatal("no session messages persisted")
	}
	var last provider.Message
	foundAssistant := false
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == "assistant" {
			last = msgs[i]
			foundAssistant = true
			break
		}
	}
	if !foundAssistant {
		t.Fatal("no assistant message persisted")
	}
	if last.Metadata == nil {
		t.Fatal("missing assistant metadata on final message")
	}
	if got := last.Metadata["terminationReason"]; got != "iteration_cap" {
		t.Fatalf("terminationReason = %#v, want iteration_cap", got)
	}

	events, err := db.ListSessionEventsSince(context.Background(), "user-1", ag.Name(), sess.SessionKey(), -1)
	if err != nil {
		t.Fatalf("ListSessionEventsSince: %v", err)
	}
	for _, evt := range events {
		if evt.Type == "turn_terminated" {
			return
		}
	}
	t.Fatalf("turn_terminated event missing: %#v", events)
}

func TestHandleMessageIterationCapTimeoutPrefersContextTimeout(t *testing.T) {
	prov := &streamRecoveryTestProvider{
		chatStreamFn: func(call int, messages []provider.Message, toolDefs []provider.Tool) (*provider.StreamReader, error) {
			switch call {
			case 1:
				return toolCallStream([]provider.ToolCall{{
					ID:   "tc-1",
					Type: "function",
					Function: provider.FunctionCall{
						Name:      "read_file",
						Arguments: `{"path":"missing.txt"}`,
					},
				}}), nil
			case 2:
				return nil, context.DeadlineExceeded
			default:
				t.Fatalf("unexpected ChatStream call %d", call)
				return nil, nil
			}
		},
	}
	ag := newStreamRecoveryTestAgent(t, prov)
	ag.maxToolIterations = 1
	sess := ag.sessions.Get("web", "", "chat-1", "")
	db := newStreamRecoveryTestStore(t)
	ctx := ContextWithStream(context.Background(), nil, db, nil, "user-1", ag.Name(), sess.SessionKey())

	out := ag.HandleMessage(ctx, providerToInbound("hello"))
	if out != "Server timeout." {
		t.Fatalf("reply = %q, want Server timeout.", out)
	}

	last := lastAssistantMessage(t, sess.GetMessages())
	if last.Metadata == nil {
		t.Fatal("missing assistant metadata on timeout final message")
	}
	if got := last.Metadata["terminationReason"]; got != "context_timeout" {
		t.Fatalf("terminationReason = %#v, want context_timeout", got)
	}

	events, err := db.ListSessionEventsSince(context.Background(), "user-1", ag.Name(), sess.SessionKey(), -1)
	if err != nil {
		t.Fatalf("ListSessionEventsSince: %v", err)
	}
	for _, evt := range events {
		if evt.Type == "turn_terminated" && strings.Contains(string(evt.Data), "context_timeout") {
			return
		}
	}
	t.Fatalf("context_timeout turn_terminated event missing: %#v", events)
}

func TestHandleMessageLoopDetectedPersistsLoopTerminationReason(t *testing.T) {
	prov := &streamRecoveryTestProvider{
		chatStreamFn: func(call int, messages []provider.Message, toolDefs []provider.Tool) (*provider.StreamReader, error) {
			switch call {
			case 1, 2, 3:
				return toolCallStream([]provider.ToolCall{{
					ID:   fmt.Sprintf("tc-%d", call),
					Type: "function",
					Function: provider.FunctionCall{
						Name:      "read_file",
						Arguments: `{"path":"missing.txt"}`,
					},
				}}), nil
			case 4:
				return singleChunkStream("Loop recovery summary"), nil

			default:
				t.Fatalf("unexpected ChatStream call %d", call)
				return nil, nil
			}
		},
	}
	ag := newStreamRecoveryTestAgent(t, prov)
	ag.maxToolIterations = 5
	sess := ag.sessions.Get("web", "", "chat-1", "")
	db := newStreamRecoveryTestStore(t)
	ctx := ContextWithStream(context.Background(), nil, db, nil, "user-1", ag.Name(), sess.SessionKey())

	out := ag.HandleMessage(ctx, providerToInbound("hello"))
	if out == "" {
		t.Fatal("expected final loop-recovery content")
	}

	msgs := sess.GetMessages()
	if len(msgs) == 0 {
		t.Fatal("no session messages persisted")
	}
	var last provider.Message
	foundAssistant := false
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == "assistant" {
			last = msgs[i]
			foundAssistant = true
			break
		}
	}
	if !foundAssistant {
		t.Fatal("no assistant message persisted")
	}
	if last.Metadata == nil {
		t.Fatal("missing assistant metadata on final message")
	}
	if got := last.Metadata["terminationReason"]; got != "loop_detected" {
		t.Fatalf("terminationReason = %#v, want loop_detected", got)
	}

	events, err := db.ListSessionEventsSince(context.Background(), "user-1", ag.Name(), sess.SessionKey(), -1)
	if err != nil {
		t.Fatalf("ListSessionEventsSince: %v", err)
	}
	for _, evt := range events {
		if evt.Type != "turn_terminated" {
			continue
		}
		if string(evt.Data) == "" {
			t.Fatal("turn_terminated event had empty payload")
		}
		if !strings.Contains(string(evt.Data), "loop_detected") {
			t.Fatalf("turn_terminated payload = %s, want loop_detected", string(evt.Data))
		}
		return
	}
	t.Fatalf("turn_terminated event missing: %#v", events)
}

func TestHandleMessageProviderMissingPersistsTerminationEvent(t *testing.T) {
	ag := newStreamRecoveryTestAgent(t, nil)
	sess := ag.sessions.Get("web", "", "chat-1", "")
	db := newStreamRecoveryTestStore(t)
	ctx := ContextWithStream(context.Background(), nil, db, nil, "user-1", ag.Name(), sess.SessionKey())

	out := ag.HandleMessage(ctx, providerToInbound("hello"))
	if out == "" {
		t.Fatal("expected provider-missing reply")
	}

	last := lastAssistantMessage(t, sess.GetMessages())
	if last.Metadata == nil {
		t.Fatal("missing assistant metadata on provider-missing message")
	}
	if got := last.Metadata["terminationReason"]; got != "provider_missing" {
		t.Fatalf("terminationReason = %#v, want provider_missing", got)
	}

	events, err := db.ListSessionEventsSince(context.Background(), "user-1", ag.Name(), sess.SessionKey(), -1)
	if err != nil {
		t.Fatalf("ListSessionEventsSince: %v", err)
	}
	for _, evt := range events {
		if evt.Type == "turn_terminated" && strings.Contains(string(evt.Data), "provider_missing") {
			return
		}
	}
	t.Fatalf("provider_missing turn_terminated event missing: %#v", events)
}

func TestHandleMessagePanicPersistsTerminationEvent(t *testing.T) {
	prov := &streamRecoveryTestProvider{
		chatStreamFn: func(call int, messages []provider.Message, toolDefs []provider.Tool) (*provider.StreamReader, error) {
			panic("provider panic")
		},
	}
	ag := newStreamRecoveryTestAgent(t, prov)
	sess := ag.sessions.Get("web", "", "chat-1", "")
	db := newStreamRecoveryTestStore(t)
	ctx := ContextWithStream(context.Background(), nil, db, nil, "user-1", ag.Name(), sess.SessionKey())

	out := ag.HandleMessage(ctx, providerToInbound("hello"))
	if out == "" {
		t.Fatal("expected panic-recovery reply")
	}

	last := lastAssistantMessage(t, sess.GetMessages())
	if last.Metadata == nil {
		t.Fatal("missing assistant metadata on panic-recovery message")
	}
	if got := last.Metadata["terminationReason"]; got != "panic_recovered" {
		t.Fatalf("terminationReason = %#v, want panic_recovered", got)
	}

	events, err := db.ListSessionEventsSince(context.Background(), "user-1", ag.Name(), sess.SessionKey(), -1)
	if err != nil {
		t.Fatalf("ListSessionEventsSince: %v", err)
	}
	for _, evt := range events {
		if evt.Type == "turn_terminated" && strings.Contains(string(evt.Data), "panic_recovered") {
			return
		}
	}
	t.Fatalf("panic_recovered turn_terminated event missing: %#v", events)
}

func TestHandleMessageContextTimeoutPersistsTerminationEvent(t *testing.T) {
	prov := &streamRecoveryTestProvider{
		chatStreamFn: func(call int, messages []provider.Message, toolDefs []provider.Tool) (*provider.StreamReader, error) {
			return nil, context.DeadlineExceeded
		},
	}
	ag := newStreamRecoveryTestAgent(t, prov)
	ag.maxToolIterations = 1
	sess := ag.sessions.Get("web", "", "chat-1", "")
	db := newStreamRecoveryTestStore(t)
	ctx := ContextWithStream(context.Background(), nil, db, nil, "user-1", ag.Name(), sess.SessionKey())

	out := ag.HandleMessage(ctx, providerToInbound("hello"))
	if out != "Server timeout." {
		t.Fatalf("reply = %q, want Server timeout.", out)
	}

	last := lastAssistantMessage(t, sess.GetMessages())
	if last.Metadata == nil {
		t.Fatal("missing assistant metadata on context-timeout message")
	}
	if got := last.Metadata["terminationReason"]; got != "context_timeout" {
		t.Fatalf("terminationReason = %#v, want context_timeout", got)
	}

	events, err := db.ListSessionEventsSince(context.Background(), "user-1", ag.Name(), sess.SessionKey(), -1)
	if err != nil {
		t.Fatalf("ListSessionEventsSince: %v", err)
	}
	for _, evt := range events {
		if evt.Type == "turn_terminated" && strings.Contains(string(evt.Data), "context_timeout") {
			return
		}
	}
	t.Fatalf("context_timeout turn_terminated event missing: %#v", events)
}

func TestHandleMessageStreamLLMErrorPersistsTerminationEvent(t *testing.T) {
	prov := &streamRecoveryTestProvider{
		chatFn: func(call int, messages []provider.Message, toolDefs []provider.Tool) (*provider.Response, error) {
			return nil, fmt.Errorf("provider boom")
		},
	}
	ag := newStreamRecoveryTestAgent(t, prov)
	ag.maxToolIterations = 1
	sess := ag.sessions.Get("web", "", "chat-1", "")
	db := newStreamRecoveryTestStore(t)
	ctx := ContextWithStream(context.Background(), nil, db, nil, "user-1", ag.Name(), sess.SessionKey())

	sr := ag.HandleMessageStream(ctx, providerToInbound("hello"))
	drainStream(t, sr)

	last := lastAssistantMessage(t, sess.GetMessages())
	if last.Metadata == nil {
		t.Fatal("missing assistant metadata on llm-error message")
	}
	if got := last.Metadata["terminationReason"]; got != "llm_error" {
		t.Fatalf("terminationReason = %#v, want llm_error", got)
	}

	events, err := db.ListSessionEventsSince(context.Background(), "user-1", ag.Name(), sess.SessionKey(), -1)
	if err != nil {
		t.Fatalf("ListSessionEventsSince: %v", err)
	}
	for _, evt := range events {
		if evt.Type == "turn_terminated" && strings.Contains(string(evt.Data), "llm_error") {
			return
		}
	}
	t.Fatalf("llm_error turn_terminated event missing: %#v", events)
}

func TestHandleMessageStreamPanicPersistsTerminationEvent(t *testing.T) {
	prov := &streamRecoveryTestProvider{
		chatFn: func(call int, messages []provider.Message, toolDefs []provider.Tool) (*provider.Response, error) {
			panic("provider panic")
		},
	}
	ag := newStreamRecoveryTestAgent(t, prov)
	ag.maxToolIterations = 1
	sess := ag.sessions.Get("web", "", "chat-1", "")
	db := newStreamRecoveryTestStore(t)
	ctx := ContextWithStream(context.Background(), nil, db, nil, "user-1", ag.Name(), sess.SessionKey())

	sr := ag.HandleMessageStream(ctx, providerToInbound("hello"))
	drainStream(t, sr)

	last := lastAssistantMessage(t, sess.GetMessages())
	if last.Metadata == nil {
		t.Fatal("missing assistant metadata on panic-recovery message")
	}
	if got := last.Metadata["terminationReason"]; got != "panic_recovered" {
		t.Fatalf("terminationReason = %#v, want panic_recovered", got)
	}

	events, err := db.ListSessionEventsSince(context.Background(), "user-1", ag.Name(), sess.SessionKey(), -1)
	if err != nil {
		t.Fatalf("ListSessionEventsSince: %v", err)
	}
	for _, evt := range events {
		if evt.Type == "turn_terminated" && strings.Contains(string(evt.Data), "panic_recovered") {
			return
		}
	}
	t.Fatalf("panic_recovered turn_terminated event missing: %#v", events)
}

func TestHandleMessageStreamContextTimeoutPersistsTerminationEvent(t *testing.T) {
	prov := &streamRecoveryTestProvider{
		chatFn: func(call int, messages []provider.Message, toolDefs []provider.Tool) (*provider.Response, error) {
			return nil, context.DeadlineExceeded
		},
	}
	ag := newStreamRecoveryTestAgent(t, prov)
	ag.maxToolIterations = 1
	sess := ag.sessions.Get("web", "", "chat-1", "")
	db := newStreamRecoveryTestStore(t)
	ctx := ContextWithStream(context.Background(), nil, db, nil, "user-1", ag.Name(), sess.SessionKey())

	sr := ag.HandleMessageStream(ctx, providerToInbound("hello"))
	drainStream(t, sr)

	last := lastAssistantMessage(t, sess.GetMessages())
	if last.Metadata == nil {
		t.Fatal("missing assistant metadata on context-timeout message")
	}
	if got := last.Metadata["terminationReason"]; got != "context_timeout" {
		t.Fatalf("terminationReason = %#v, want context_timeout", got)
	}

	events, err := db.ListSessionEventsSince(context.Background(), "user-1", ag.Name(), sess.SessionKey(), -1)
	if err != nil {
		t.Fatalf("ListSessionEventsSince: %v", err)
	}
	for _, evt := range events {
		if evt.Type == "turn_terminated" && strings.Contains(string(evt.Data), "context_timeout") {
			return
		}
	}
	t.Fatalf("context_timeout turn_terminated event missing: %#v", events)
}

func TestHandleMessageStreamLoopDetectedPersistsLoopTerminationReason(t *testing.T) {
	prov := &streamRecoveryTestProvider{
		chatFn: func(call int, messages []provider.Message, toolDefs []provider.Tool) (*provider.Response, error) {
			return &provider.Response{
				ToolCalls: []provider.ToolCall{{
					ID:   fmt.Sprintf("tc-%d", call),
					Type: "function",
					Function: provider.FunctionCall{
						Name:      "read_file",
						Arguments: `{"path":"missing.txt"}`,
					},
				}},
			}, nil
		},
		chatStreamFn: func(call int, messages []provider.Message, toolDefs []provider.Tool) (*provider.StreamReader, error) {
			if call != 1 {
				t.Fatalf("unexpected ChatStream call %d", call)
			}
			return singleChunkStream("Loop recovery summary"), nil
		},
	}
	ag := newStreamRecoveryTestAgent(t, prov)
	ag.maxToolIterations = 5
	sess := ag.sessions.Get("web", "", "chat-1", "")
	db := newStreamRecoveryTestStore(t)
	ctx := ContextWithStream(context.Background(), nil, db, nil, "user-1", ag.Name(), sess.SessionKey())

	sr := ag.HandleMessageStream(ctx, providerToInbound("hello"))
	drainStream(t, sr)

	last := lastAssistantMessage(t, sess.GetMessages())
	if last.Metadata == nil {
		t.Fatal("missing assistant metadata on final message")
	}
	if got := last.Metadata["terminationReason"]; got != "loop_detected" {
		t.Fatalf("terminationReason = %#v, want loop_detected", got)
	}

	events, err := db.ListSessionEventsSince(context.Background(), "user-1", ag.Name(), sess.SessionKey(), -1)
	if err != nil {
		t.Fatalf("ListSessionEventsSince: %v", err)
	}
	for _, evt := range events {
		if evt.Type == "turn_terminated" && strings.Contains(string(evt.Data), "loop_detected") {
			return
		}
	}
	t.Fatalf("loop_detected turn_terminated event missing: %#v", events)
}
