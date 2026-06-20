package channels

import (
	"context"
	"testing"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/bus"
)

func TestRunWithLeaseReturnsWhenChannelIgnoresCancel(t *testing.T) {
	oldTimeout := channelStopTimeout
	channelStopTimeout = 10 * time.Millisecond
	t.Cleanup(func() { channelStopTimeout = oldTimeout })

	ch := &blockingChannel{
		started: make(chan struct{}),
		unblock: make(chan struct{}),
	}
	t.Cleanup(func() { close(ch.unblock) })

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		runWithLease(ctx, ch, NopLeaser{}, "holder")
		close(done)
	}()

	select {
	case <-ch.started:
	case <-time.After(time.Second):
		t.Fatal("channel did not start")
	}

	cancel()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("runWithLease did not return after channel stop timeout")
	}
}

type blockingChannel struct {
	started chan struct{}
	unblock chan struct{}
}

func (b *blockingChannel) Name() string        { return "blocking" }
func (b *blockingChannel) AccountID() string   { return "account" }
func (b *blockingChannel) BotUsername() string { return "bot" }

func (b *blockingChannel) Start(context.Context) error {
	close(b.started)
	<-b.unblock
	return nil
}

func (b *blockingChannel) Send(string, string) error             { return nil }
func (b *blockingChannel) SendMessage(bus.OutboundMessage) error { return nil }
func (b *blockingChannel) SendTyping(string) error               { return nil }
