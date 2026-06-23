package agent

import "github.com/fastclaw-ai/fastclaw/internal/bus"

func slashRequiresAdmin(cmd string, msg bus.InboundMessage) bool {
	if !writeSlashCommands[cmd] {
		return false
	}
	if (cmd == "/new" || cmd == "/reset") && msg.PeerKind != "group" {
		return false
	}
	return true
}
