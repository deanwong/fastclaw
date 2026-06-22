package gateway

import (
	"context"

	"github.com/fastclaw-ai/fastclaw/internal/bus"
	"github.com/fastclaw-ai/fastclaw/internal/channels"
	"github.com/fastclaw-ai/fastclaw/internal/logx"
	"github.com/fastclaw-ai/fastclaw/internal/taskqueue"
)

type imStreamTurns struct {
	weCom   *weComStreamTurn
	feishu  *feishuCardStreamTurn
	agentID string
	chatID  string
	channel string
	account string
	chanMgr *channels.Manager
}

func beginIMStreams(ctx context.Context, chanMgr *channels.Manager, task *taskqueue.Task) (context.Context, imStreamTurns) {
	ctx, weComStream := beginWeComStream(ctx, chanMgr, task)
	ctx, feishuCardStream := beginFeishuCardStream(ctx, chanMgr, task)
	return ctx, imStreamTurns{
		weCom:   weComStream,
		feishu:  feishuCardStream,
		agentID: task.AgentID,
		chatID:  task.Message.ChatID,
		channel: task.Message.Channel,
		account: task.AccountID,
		chanMgr: chanMgr,
	}
}

func finishIMStream(ctx context.Context, streams imStreamTurns, text string, items []bus.MediaItem) bool {
	if streams.weCom != nil {
		if len(items) > 0 {
			text = appendWeComAttachmentNotice(text, len(items))
			logx.Info(ctx, "wecom outbound media omitted in v1", "agent", streams.agentID, "chat", streams.chatID, "count", len(items))
		}
		streams.weCom.Finish(ctx, text)
		return true
	}
	if streams.feishu != nil {
		if err := streams.feishu.Finish(ctx, text); err != nil {
			logx.Warn(ctx, "feishu card stream finish failed; skipping plain-text fallback",
				"agent", streams.agentID, "chat", streams.chatID, "attachments", len(items), "error", err)
			return true
		}
		logx.Info(ctx, "feishu card stream finished", "agent", streams.agentID, "chat", streams.chatID, "attachments", len(items))
		if len(items) > 0 {
			go sendStreamAttachments(ctx, streams, items)
		}
		return true
	}
	return false
}

func sendStreamAttachments(ctx context.Context, streams imStreamTurns, items []bus.MediaItem) {
	if streams.chanMgr == nil {
		logx.Warn(ctx, "stream attachments skipped: channel manager unavailable",
			"agent", streams.agentID, "chat", streams.chatID, "count", len(items))
		return
	}
	ch := streams.chanMgr.Get(streams.channel, streams.account)
	if ch == nil {
		logx.Warn(ctx, "stream attachments skipped: channel unavailable",
			"agent", streams.agentID, "channel", streams.channel, "account", streams.account, "chat", streams.chatID, "count", len(items))
		return
	}
	msg := bus.OutboundMessage{
		Channel:    streams.channel,
		AccountID:  streams.account,
		AgentID:    streams.agentID,
		ChatID:     streams.chatID,
		MediaItems: items,
	}
	logx.Info(ctx, "stream attachments sending", "agent", streams.agentID, "channel", streams.channel, "chat", streams.chatID, "count", len(items))
	if err := ch.SendMessage(msg); err != nil {
		logx.Warn(ctx, "stream attachments send failed", "agent", streams.agentID, "chat", streams.chatID, "error", err)
		notify := bus.OutboundMessage{
			Channel:   streams.channel,
			AccountID: streams.account,
			AgentID:   streams.agentID,
			ChatID:    streams.chatID,
			Text:      "附件发送失败，请查看服务日志。",
		}
		if notifyErr := ch.SendMessage(notify); notifyErr != nil {
			logx.Warn(ctx, "stream attachments failure notice failed", "agent", streams.agentID, "chat", streams.chatID, "error", notifyErr)
		}
	}
}
