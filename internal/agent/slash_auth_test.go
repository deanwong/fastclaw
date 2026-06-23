package agent

import (
	"strings"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/bus"
)

func TestSlashIMNoAdminsFallsBackToOwnerOnly(t *testing.T) {
	a := newSlashTestAgent(t)
	msg := bus.InboundMessage{Channel: "telegram", UserID: "u_other", Text: "/model gpt-4o"}
	res := a.handleSlashCommand(msg)
	if !res.handled || !strings.Contains(res.reply, "只有 agent owner / admin") {
		t.Fatalf("non-owner /model should be refused, got handled=%v reply=%q", res.handled, res.reply)
	}

	msg.UserID = a.ownerUserID
	res = a.handleSlashCommand(msg)
	if !res.handled || strings.Contains(res.reply, "只有 agent owner / admin") {
		t.Fatalf("owner /model should pass auth gate, got handled=%v reply=%q", res.handled, res.reply)
	}
}

func TestSlashResetSelfServiceOnlyOutsideGroup(t *testing.T) {
	a := newSlashTestAgent(t)
	dm := bus.InboundMessage{Channel: "telegram", UserID: "u_other", Text: "/reset", ChatID: "dm-1"}
	res := a.handleSlashCommand(dm)
	if !res.handled || strings.Contains(res.reply, "只有 agent owner / admin") {
		t.Fatalf("DM /reset should not require admin, got handled=%v reply=%q", res.handled, res.reply)
	}

	group := dm
	group.PeerKind = "group"
	res = a.handleSlashCommand(group)
	if !res.handled || !strings.Contains(res.reply, "只有 agent owner / admin") {
		t.Fatalf("group /reset should require admin, got handled=%v reply=%q", res.handled, res.reply)
	}
}

func TestSlashRequiresAdminPrivateSessionReset(t *testing.T) {
	tests := []struct {
		name     string
		cmd      string
		peerKind string
		want     bool
	}{
		{name: "new in dm", cmd: "/new", peerKind: "dm", want: false},
		{name: "reset in dm", cmd: "/reset", peerKind: "dm", want: false},
		{name: "new with legacy empty peer kind", cmd: "/new", want: false},
		{name: "new in group", cmd: "/new", peerKind: "group", want: true},
		{name: "reset in group", cmd: "/reset", peerKind: "group", want: true},
		{name: "model in dm", cmd: "/model", peerKind: "dm", want: true},
		{name: "read command", cmd: "/status", peerKind: "group", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg := bus.InboundMessage{PeerKind: tt.peerKind}
			if got := slashRequiresAdmin(tt.cmd, msg); got != tt.want {
				t.Fatalf("slashRequiresAdmin(%q, peer=%q) = %v, want %v", tt.cmd, tt.peerKind, got, tt.want)
			}
		})
	}
}
