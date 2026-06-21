package gateway

import (
	"context"
	"log/slog"

	"github.com/fastclaw-ai/fastclaw/internal/bus"
	"github.com/fastclaw-ai/fastclaw/internal/channels"
	"github.com/fastclaw-ai/fastclaw/internal/taskqueue"
)

type imStreamTurns struct {
	weCom   *weComStreamTurn
	feishu  *feishuCardStreamTurn
	agentID string
	chatID  string
}

func beginIMStreams(ctx context.Context, chanMgr *channels.Manager, task *taskqueue.Task) (context.Context, imStreamTurns) {
	ctx, weComStream := beginWeComStream(ctx, chanMgr, task)
	ctx, feishuCardStream := beginFeishuCardStream(ctx, chanMgr, task)
	return ctx, imStreamTurns{
		weCom:   weComStream,
		feishu:  feishuCardStream,
		agentID: task.AgentID,
		chatID:  task.Message.ChatID,
	}
}

func finishIMStream(ctx context.Context, streams imStreamTurns, text string, items []bus.MediaItem) bool {
	if streams.weCom != nil {
		if len(items) > 0 {
			text = appendWeComAttachmentNotice(text, len(items))
			slog.Info("wecom outbound media omitted in v1", "agent", streams.agentID, "chat", streams.chatID, "count", len(items))
		}
		streams.weCom.Finish(ctx, text)
		return true
	}
	if streams.feishu != nil {
		if len(items) > 0 {
			slog.Info("feishu card stream outbound media omitted", "agent", streams.agentID, "chat", streams.chatID, "count", len(items))
		}
		if err := streams.feishu.Finish(ctx, text); err != nil {
			return false
		}
		return true
	}
	return false
}
