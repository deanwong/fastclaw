package gateway

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/agent"
	"github.com/fastclaw-ai/fastclaw/internal/channels"
	"github.com/fastclaw-ai/fastclaw/internal/logx"
	"github.com/fastclaw-ai/fastclaw/internal/taskqueue"
)

const (
	feishuCardStreamMinInterval = 800 * time.Millisecond
	feishuCardStreamPlaceholder = "正在生成..."
)

type feishuCardStreamTurn struct {
	events chan agent.ChatEvent
	stream channels.CardStream
	chatID string
	done   chan struct{}
	once   sync.Once
}

func beginFeishuCardStream(ctx context.Context, chanMgr *channels.Manager, task *taskqueue.Task) (context.Context, *feishuCardStreamTurn) {
	if task == nil || task.Message.Channel != "feishu" || chanMgr == nil {
		return ctx, nil
	}
	ch := chanMgr.Get(task.Message.Channel, task.AccountID)
	streaming, ok := ch.(channels.CardStreamingChannel)
	if !ok || streaming == nil {
		return ctx, nil
	}
	stream, err := streaming.BeginCardStream(ctx, task.Message.ChatID)
	if err != nil {
		logx.Warn(ctx, "feishu card stream unavailable; falling back to final text",
			"account", task.AccountID, "chat", task.Message.ChatID, "error", err)
		return ctx, nil
	}
	turn := &feishuCardStreamTurn{
		events: make(chan agent.ChatEvent, 128),
		stream: stream,
		chatID: task.Message.ChatID,
		done:   make(chan struct{}),
	}
	go turn.run(ctx)
	ctx = agent.ContextWithStream(ctx, turn.events, nil, nil, task.OwnerUserID, task.AgentID, "")
	return ctx, turn
}

func (t *feishuCardStreamTurn) run(ctx context.Context) {
	defer close(t.done)
	ticker := time.NewTicker(feishuCardStreamMinInterval)
	defer ticker.Stop()

	var full strings.Builder
	lastSent := ""

	send := func(text string) {
		text = strings.TrimSpace(text)
		if text == "" || text == lastSent {
			return
		}
		if err := t.stream.Update(ctx, text); err != nil {
			logx.Warn(ctx, "feishu card stream update failed", "chat", t.chatID, "error", err)
			return
		}
		lastSent = text
	}

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if full.Len() > 0 {
				send(full.String())
			}
		case evt, ok := <-t.events:
			if !ok {
				return
			}
			if evt.Type != "content_delta" {
				continue
			}
			if delta, _ := evt.Data["delta"].(string); delta != "" {
				full.WriteString(delta)
			}
		}
	}
}

func (t *feishuCardStreamTurn) Finish(ctx context.Context, text string) error {
	if t == nil {
		return nil
	}
	var finishErr error
	t.once.Do(func() {
		close(t.events)
		<-t.done
		text = strings.TrimSpace(text)
		if text == "" {
			text = feishuCardStreamPlaceholder
		}
		if err := t.stream.Finish(ctx, text); err != nil {
			logx.Warn(ctx, "feishu final card stream update failed", "chat", t.chatID, "error", err)
			finishErr = err
		}
	})
	return finishErr
}
