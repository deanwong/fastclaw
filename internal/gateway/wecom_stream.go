package gateway

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/fastclaw-ai/fastclaw/internal/agent"
	"github.com/fastclaw-ai/fastclaw/internal/channels"
	"github.com/fastclaw-ai/fastclaw/internal/logx"
	"github.com/fastclaw-ai/fastclaw/internal/taskqueue"
)

const (
	weComReqIDKey          = "wecom.req_id"
	weComStreamMinInterval = 2 * time.Second
	weComStreamPlaceholder = "正在处理..."
)

type weComStreamTurn struct {
	events   chan agent.ChatEvent
	streamID string
	reqID    string
	chatID   string
	channel  channels.StreamingReplyChannel
	done     chan struct{}
	once     sync.Once
}

func beginWeComStream(ctx context.Context, chanMgr *channels.Manager, task *taskqueue.Task) (context.Context, *weComStreamTurn) {
	if task == nil || task.Message.Channel != "wecom" {
		return ctx, nil
	}
	reqID := task.Message.ChannelData[weComReqIDKey]
	if reqID == "" || chanMgr == nil {
		return ctx, nil
	}
	ch := chanMgr.Get(task.Message.Channel, task.AccountID)
	streaming, ok := ch.(channels.StreamingReplyChannel)
	if !ok || streaming == nil {
		return ctx, nil
	}
	turn := &weComStreamTurn{
		events:   make(chan agent.ChatEvent, 128),
		streamID: uuid.NewString(),
		reqID:    reqID,
		chatID:   task.Message.ChatID,
		channel:  streaming,
		done:     make(chan struct{}),
	}
	go turn.run(ctx)
	ctx = agent.ContextWithStream(ctx, turn.events, nil, nil, task.OwnerUserID, task.AgentID, "")
	return ctx, turn
}

func (t *weComStreamTurn) run(ctx context.Context) {
	defer close(t.done)
	ticker := time.NewTicker(weComStreamMinInterval)
	defer ticker.Stop()

	var full strings.Builder
	lastSent := ""

	send := func(text string, finish bool) {
		text = strings.TrimSpace(text)
		if text == "" {
			return
		}
		if text == lastSent && !finish {
			return
		}
		if err := t.channel.SendStreamReply(ctx, t.reqID, t.streamID, t.chatID, text, finish); err != nil {
			logx.Warn(ctx, "wecom stream update failed", "chat", t.chatID, "error", err)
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
				send(full.String(), false)
			}
		case evt, ok := <-t.events:
			if !ok {
				// Do not emit an extra non-final frame here. WeCom expects
				// replies with the same req_id to be serialized by server ack;
				// sending a just-before-final update can trigger errcode 6000.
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

func (t *weComStreamTurn) Finish(ctx context.Context, text string) {
	if t == nil {
		return
	}
	t.once.Do(func() {
		close(t.events)
		<-t.done
		text = strings.TrimSpace(text)
		if text == "" {
			text = weComStreamPlaceholder
		}
		if err := t.channel.SendStreamReply(ctx, t.reqID, t.streamID, t.chatID, text, true); err != nil {
			logx.Warn(ctx, "wecom final stream update failed", "chat", t.chatID, "error", err)
		}
	})
}

func appendWeComAttachmentNotice(text string, count int) string {
	notice := fmt.Sprintf("（WeCom v1 暂不支持发送 %d 个附件，已忽略。）", count)
	text = strings.TrimSpace(text)
	if text == "" {
		return notice
	}
	return text + "\n\n" + notice
}
