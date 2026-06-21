package gateway

import (
	"context"
	"sync"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/agent"
	"github.com/fastclaw-ai/fastclaw/internal/bus"
	"github.com/fastclaw-ai/fastclaw/internal/channels"
)

type fakeCardStream struct {
	finished bool
}

func (s *fakeCardStream) Update(context.Context, string) error {
	return nil
}

func (s *fakeCardStream) Finish(context.Context, string) error {
	s.finished = true
	return nil
}

type fakeFeishuStreamChannel struct {
	stream *fakeCardStream

	mu   sync.Mutex
	sent []bus.OutboundMessage
}

func (c *fakeFeishuStreamChannel) Name() string        { return "feishu" }
func (c *fakeFeishuStreamChannel) AccountID() string   { return "cli_test" }
func (c *fakeFeishuStreamChannel) BotUsername() string { return "" }
func (c *fakeFeishuStreamChannel) Start(context.Context) error {
	return nil
}
func (c *fakeFeishuStreamChannel) Send(string, string) error {
	return nil
}
func (c *fakeFeishuStreamChannel) SendTyping(string) error {
	return nil
}
func (c *fakeFeishuStreamChannel) BeginCardStream(context.Context, string) (channels.CardStream, error) {
	c.stream = &fakeCardStream{}
	return c.stream, nil
}
func (c *fakeFeishuStreamChannel) SendMessage(msg bus.OutboundMessage) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sent = append(c.sent, msg)
	return nil
}

func TestFinishIMStreamSendsFeishuAttachmentsAfterCardFinish(t *testing.T) {
	ch := &fakeFeishuStreamChannel{}
	mb := bus.New()
	mgr := channels.NewManager(mb)
	mgr.Register(ch)

	stream, err := ch.BeginCardStream(context.Background(), "oc_1")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	close(done)
	streams := imStreamTurns{
		feishu:  &feishuCardStreamTurn{events: make(chan agent.ChatEvent), stream: stream, chatID: "oc_1", done: done},
		agentID: "agt_1",
		chatID:  "oc_1",
		channel: "feishu",
		account: "cli_test",
		chanMgr: mgr,
	}

	ok := finishIMStream(context.Background(), streams, "done", []bus.MediaItem{
		{Filename: "test.md", ContentType: "text/markdown", Bytes: []byte("hello")},
	})
	if !ok {
		t.Fatal("finishIMStream returned false")
	}
	if !ch.stream.finished {
		t.Fatal("card stream was not finished before attachment send")
	}
	if len(ch.sent) != 1 {
		t.Fatalf("sent messages = %d, want 1 attachment message", len(ch.sent))
	}
	if got := len(ch.sent[0].MediaItems); got != 1 {
		t.Fatalf("MediaItems = %d, want 1", got)
	}
}
