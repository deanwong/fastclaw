package gateway

import (
	"context"
	"encoding/base64"
	"log/slog"
	"strings"

	"github.com/fastclaw-ai/fastclaw/internal/agent"
	"github.com/fastclaw-ai/fastclaw/internal/bus"
)

func (g *Gateway) materializeInboundAttachments(ctx context.Context, ag *agent.Agent, msg bus.InboundMessage) bus.InboundMessage {
	if ag == nil || len(msg.Attachments) == 0 {
		return msg
	}
	atts := make([]agent.Attachment, 0, len(msg.Attachments))
	for _, item := range msg.Attachments {
		if len(item.Bytes) == 0 {
			continue
		}
		contentType := strings.TrimSpace(item.ContentType)
		if contentType == "" {
			contentType = "application/octet-stream"
		}
		atts = append(atts, agent.Attachment{
			URL:  "data:" + contentType + ";base64," + base64.StdEncoding.EncodeToString(item.Bytes),
			Name: item.Filename,
		})
	}
	msg.Attachments = nil
	if len(atts) == 0 {
		msg.Text = appendInboundAttachmentNote(msg.Text, "用户上传了文件，但文件内容为空，未写入 workspace。")
		return msg
	}
	paths, err := ag.WriteSessionAttachments(ctx, msg.ChatID, msg.ProjectID, atts)
	if err != nil {
		slog.Warn("inbound attachment materialize failed",
			"agent", ag.Name(), "channel", msg.Channel, "chat_id", msg.ChatID, "error", err)
		msg.Text = appendInboundAttachmentNote(msg.Text, "用户上传了文件，但写入 workspace 失败，当前无法读取。")
		return msg
	}
	if len(paths) == 0 {
		msg.Text = appendInboundAttachmentNote(msg.Text, "用户上传了文件，但未成功写入 workspace。")
		return msg
	}
	msg.Text = appendInboundAttachmentNote(msg.Text, inboundAttachmentPathsNote(paths))
	return msg
}

func inboundAttachmentPathsNote(paths []string) string {
	var b strings.Builder
	b.WriteString("用户上传了文件，可在 workspace 中读取：")
	for _, p := range paths {
		p = strings.TrimPrefix(p, "/")
		if p == "" {
			continue
		}
		b.WriteString("\n- /workspace/")
		b.WriteString(p)
	}
	return b.String()
}

func appendInboundAttachmentNote(text, note string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return note
	}
	return text + "\n\n" + note
}
