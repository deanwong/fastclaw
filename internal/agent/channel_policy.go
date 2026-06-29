package agent

import (
	"context"
	"fmt"
	"github.com/fastclaw-ai/fastclaw/internal/bus"
	"github.com/fastclaw-ai/fastclaw/internal/channels"
	"github.com/fastclaw-ai/fastclaw/internal/logx"
	"os"
	"strings"
)

func defaultClientCapsForInbound(msg bus.InboundMessage) ClientCaps {
	return ClientCaps{
		SupportsSplitReply: isIMChannel(msg.Channel),
		SupportsMedia:      isIMChannel(msg.Channel),
	}
}

// senderMetadata extracts UI-only sender identity off an inbound IM
// message (Discord/Telegram/Slack/...) and returns a metadata map ready
// to attach to the persisted user-role Message. The web chat panel
// reads these fields back via WebChatHistory to render an avatar +
// nickname header on each bubble. Returns nil for web chats and any
// other caller that doesn't populate SenderName so we don't bloat
// session_messages rows with empty maps.
//
// The map is deliberately not Marshal()-strict — provider serializers
// ignore Message.Metadata, so anything we put here stays out of the
// LLM payload. The nickname is still funneled to the LLM via the
// `\[nickname\]: ` prefix on Message.Content (set by callers).
func senderMetadata(msg bus.InboundMessage) map[string]any {
	if msg.SenderName == "" {
		return nil
	}
	md := map[string]any{
		"senderName":    msg.SenderName,
		"senderChannel": msg.Channel,
	}
	if msg.UserID != "" {
		md["senderId"] = msg.UserID
	}
	if msg.SenderAvatarURL != "" {
		md["senderAvatarUrl"] = msg.SenderAvatarURL
	}
	return md
}

// renderChannelHints emits per-turn protocol notes that the LLM can
// only honor if it knows about them. Today there's exactly one: IM
// channels with a single-message-per-bubble UI accept the
// channels.SplitMessageMarker token as "split this reply into multiple
// bubbles." The marker constant is colocated with the splitter in
// internal/channels/base.go so changing the wire token only touches
// one place; the actual split happens in the channels manager's
// dispatcher, uniformly across all IM adapters.
func renderChannelHints(msg bus.InboundMessage, splitEnabled bool) string {
	return renderChannelHintsForCaps(defaultClientCapsForInbound(msg), splitEnabled)
}

func renderChannelHintsForCaps(caps ClientCaps, splitEnabled bool) string {
	if !splitEnabled || !caps.SupportsSplitReply {
		return ""
	}
	return renderSplitReplyHint()
}

func renderSplitReplyHint() string {
	return "## Reply Format\n\n" +
		"This channel renders one chat bubble per message. To split your " +
		"reply into separate bubbles, write `" + channels.SplitMessageMarker +
		"` on its own line between the parts. Each part is sent as a " +
		"distinct message in order.\n\n" +
		"Use this when a short, conversational, multi-beat reply reads more " +
		"naturally than one long block (e.g. \"好。\\n" + channels.SplitMessageMarker +
		"\\n第一条先到了。\\n" + channels.SplitMessageMarker + "\\n第二条在这。\"). " +
		"For a single coherent answer, just reply normally — no marker needed."
}

// isIMChannel returns true for channels with single-message-per-bubble
// UX where splitting one logical reply into multiple sequential
// messages reads naturally. Web/API channels render long replies in
// place — splitting there adds nothing.
func isIMChannel(channel string) bool {
	switch channel {
	case "wechat", "telegram", "discord", "slack", "line", "feishu":
		return true
	}
	return false
}

// renderSender emits a per-turn system block naming who the message
// came from on the originating IM channel. Used for GROUP messages so
// the LLM can attribute each turn to the right speaker.
func renderSender(msg bus.InboundMessage) string {
	if msg.SenderName == "" {
		return ""
	}
	if msg.PeerKind != "group" {
		return ""
	}
	var b strings.Builder
	b.WriteString("## Current Sender\n\nThe latest user turn was sent by:\n")
	fmt.Fprintf(&b, "- channel: %s\n", msg.Channel)
	fmt.Fprintf(&b, "- username: %s\n", msg.SenderName)
	if msg.UserID != "" {
		fmt.Fprintf(&b, "- user_id: %s\n", msg.UserID)
	}
	if msg.PeerKind != "" {
		fmt.Fprintf(&b, "- peer_kind: %s\n", msg.PeerKind)
	}
	return b.String()
}

// joinReplyParts joins accumulated assistant text segments with
// channels.SplitMessageMarker so manager.dispatchOutbound can deliver
// them as separate IM bubbles when AllowSplit is true. Channels
// without AllowSplit collapse the marker to a newline at dispatch
// time, so users still see every segment in one message instead of
// dropping all but the last.
func joinReplyParts(parts []string) string {
	out := parts[:0:0]
	for _, p := range parts {
		if strings.TrimSpace(p) != "" {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		return ""
	}
	if len(out) == 1 {
		return out[0]
	}
	return strings.Join(out, channels.SplitMessageMarker)
}

// extractMediaPaths scans tool output for MEDIA: lines and returns file paths.
// The MEDIA: protocol is used by OpenClaw skills to attach files to chat messages.
func extractMediaPaths(output string) []string {
	var paths []string
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "MEDIA:") {
			path := strings.TrimSpace(strings.TrimPrefix(line, "MEDIA:"))
			if path != "" {
				if _, err := os.Stat(path); err == nil {
					paths = append(paths, path)
				}
			}
		}
	}
	return paths
}

// sendMediaFiles sends extracted MEDIA: files to the outbound bus.
func (a *Agent) sendMediaFiles(ctx context.Context, msg bus.InboundMessage, mediaPaths []string) {
	if len(mediaPaths) == 0 || a.messageBus == nil {
		return
	}
	outMsg := bus.OutboundMessage{
		Channel:    msg.Channel,
		AccountID:  msg.AccountID,
		ChatID:     msg.ChatID,
		MediaPaths: mediaPaths,
		AllowSplit: a.splitReplies,
	}
	select {
	case a.messageBus.Outbound <- outMsg:
	default:
		logx.Warn(ctx, "outbound channel full, dropping media message", "agent", a.name)
	}
}
