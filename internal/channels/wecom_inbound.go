package channels

import (
	"context"
	"errors"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/bus"
)

func (w *WeCom) enqueueInbound(ctx context.Context, msg bus.InboundMessage) error {
	timer := time.NewTimer(weComInboundSendTimeout)
	defer timer.Stop()
	select {
	case w.bus.Inbound <- msg:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return errors.New("inbound enqueue timed out")
	}
}

func (w *WeCom) mentionsForMessage(msg weComMessage) []string {
	if msg.ChatType != "group" {
		return nil
	}
	// WeCom intelligent robot callbacks are delivered to the addressed bot.
	// The gateway routes group messages by checking Mentions against the
	// receiving adapter's BotUsername, so inject this bot's ID to preserve
	// normal mention-only behavior.
	return []string{w.botID}
}
