package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTurnStateIsolatedPerContext(t *testing.T) {
	r := NewRegistry("", "")

	turnA := r.NewTurnState()
	turnA.SessionID = "session-a"
	turnA.ProjectID = "project-a"
	turnA.MessageChannel = "web"
	turnA.MessageChatID = "chat-a"
	turnA.GoalSessionKey = "goal-a"
	turnA.ChatterUserID = "user-a"
	turnA.EnterpriseIdentity = EnterpriseIdentityContext{Resolved: true, Found: true, Provider: "corp_gateway", ExternalID: "W-A"}
	turnA.CallerIsAdmin = true
	turnA.SkillDirs = []string{"/skills/a"}

	turnB := r.NewTurnState()
	turnB.SessionID = "session-b"
	turnB.ProjectID = "project-b"
	turnB.MessageChannel = "discord"
	turnB.MessageChatID = "chat-b"
	turnB.GoalSessionKey = "goal-b"
	turnB.ChatterUserID = "user-b"
	turnB.EnterpriseIdentity = EnterpriseIdentityContext{Resolved: true, Found: true, Provider: "corp_gateway", ExternalID: "W-B"}
	turnB.CallerIsAdmin = false
	turnB.SkillDirs = []string{"/skills/b"}

	ctxA := WithTurnState(context.Background(), turnA)
	ctxB := WithTurnState(context.Background(), turnB)

	if got := r.sessionIDFor(ctxA); got != "session-a" {
		t.Fatalf("session A = %q, want session-a", got)
	}
	if got := r.sessionIDFor(ctxB); got != "session-b" {
		t.Fatalf("session B = %q, want session-b", got)
	}
	if got := r.projectIDFor(ctxA); got != "project-a" {
		t.Fatalf("project A = %q, want project-a", got)
	}
	if got := r.projectIDFor(ctxB); got != "project-b" {
		t.Fatalf("project B = %q, want project-b", got)
	}
	if got := r.messageChannelFor(ctxA); got != "web" {
		t.Fatalf("channel A = %q, want web", got)
	}
	if got := r.messageChannelFor(ctxB); got != "discord" {
		t.Fatalf("channel B = %q, want discord", got)
	}
	if got := r.messageChatIDFor(ctxA); got != "chat-a" {
		t.Fatalf("chat A = %q, want chat-a", got)
	}
	if got := r.messageChatIDFor(ctxB); got != "chat-b" {
		t.Fatalf("chat B = %q, want chat-b", got)
	}
	if got := r.goalSessionKeyFor(ctxA); got != "goal-a" {
		t.Fatalf("goal A = %q, want goal-a", got)
	}
	if got := r.goalSessionKeyFor(ctxB); got != "goal-b" {
		t.Fatalf("goal B = %q, want goal-b", got)
	}
	if got := r.chatterUserIDFor(ctxA); got != "user-a" {
		t.Fatalf("chatter A = %q, want user-a", got)
	}
	if got := r.chatterUserIDFor(ctxB); got != "user-b" {
		t.Fatalf("chatter B = %q, want user-b", got)
	}
	if got := r.chatterWorkcodeFor(ctxA); got != "W-A" {
		t.Fatalf("workcode A = %q, want W-A", got)
	}
	if got := r.chatterWorkcodeFor(ctxB); got != "W-B" {
		t.Fatalf("workcode B = %q, want W-B", got)
	}
	if got := ChatterEnterpriseIdentityFromContext(ctxA); got != turnA.EnterpriseIdentity {
		t.Fatalf("enterprise identity A = %#v, want %#v", got, turnA.EnterpriseIdentity)
	}
	if got := ChatterEnterpriseIdentityFromContext(ctxB); got != turnB.EnterpriseIdentity {
		t.Fatalf("enterprise identity B = %#v, want %#v", got, turnB.EnterpriseIdentity)
	}
	if !r.callerIsAdminFor(ctxA) {
		t.Fatal("caller A should be admin")
	}
	if r.callerIsAdminFor(ctxB) {
		t.Fatal("caller B should not be admin")
	}
	if got := r.skillDirsFor(ctxA); len(got) != 1 || got[0] != "/skills/a" {
		t.Fatalf("skill dirs A = %#v, want [/skills/a]", got)
	}
	if got := r.skillDirsFor(ctxB); len(got) != 1 || got[0] != "/skills/b" {
		t.Fatalf("skill dirs B = %#v, want [/skills/b]", got)
	}
}

func TestEnsureChatterEnterpriseIdentityCachesOnTurnState(t *testing.T) {
	turn := &TurnState{ChatterUserID: "u-1"}
	ctx := WithTurnState(context.Background(), turn)
	calls := 0
	resolve := func(ctx context.Context, userID string) (EnterpriseIdentityContext, error) {
		calls++
		if userID != "u-1" {
			t.Fatalf("userID = %q", userID)
		}
		return EnterpriseIdentityContext{
			Found:      true,
			Provider:   "corp_gateway",
			ExternalID: " W12345 ",
		}, nil
	}
	first, err := EnsureChatterEnterpriseIdentity(ctx, resolve)
	if err != nil {
		t.Fatalf("first ensure: %v", err)
	}
	second, err := EnsureChatterEnterpriseIdentity(ctx, resolve)
	if err != nil {
		t.Fatalf("second ensure: %v", err)
	}
	if calls != 1 {
		t.Fatalf("resolve calls = %d, want 1", calls)
	}
	if !first.Resolved || !first.Found || first.ExternalID != "W12345" {
		t.Fatalf("first identity = %#v", first)
	}
	if second != first {
		t.Fatalf("second identity = %#v, want %#v", second, first)
	}
}

func TestTurnFailureCacheIsolatedPerContext(t *testing.T) {
	r := NewRegistry("", "")
	ctxA := WithTurnState(context.Background(), r.NewTurnState())
	ctxB := WithTurnState(context.Background(), r.NewTurnState())

	r.RecordToolFailureWithContext(ctxA, "web_fetch", `{"url":"https://a.example"}`, "404")
	r.RecordToolFailureWithContext(ctxB, "web_fetch", `{"url":"https://b.example"}`, "500")

	if got := r.PriorFailureWithContext(ctxA, "web_fetch", `{"url":"https://a.example"}`); got != "404" {
		t.Fatalf("ctxA failure = %q, want 404", got)
	}
	if got := r.PriorFailureWithContext(ctxB, "web_fetch", `{"url":"https://b.example"}`); got != "500" {
		t.Fatalf("ctxB failure = %q, want 500", got)
	}
	if got := r.PriorFailureWithContext(ctxA, "web_fetch", `{"url":"https://b.example"}`); got != "" {
		t.Fatalf("ctxA saw ctxB failure %q", got)
	}
	if got := r.PriorFailureWithContext(ctxB, "web_fetch", `{"url":"https://a.example"}`); got != "" {
		t.Fatalf("ctxB saw ctxA failure %q", got)
	}
}

func TestLoadSkillUsesTurnLocalSkillDirs(t *testing.T) {
	dirA := t.TempDir()
	dirB := t.TempDir()
	skillName := "reporter"
	skillA := filepath.Join(dirA, skillName)
	skillB := filepath.Join(dirB, skillName)
	if err := os.MkdirAll(skillA, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(skillB, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillA, "SKILL.md"), []byte("from A"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillB, "SKILL.md"), []byte("from B"), 0o644); err != nil {
		t.Fatal(err)
	}

	r := NewRegistry("", "")
	RegisterLoadSkill(r, nil)

	args, err := json.Marshal(map[string]string{"name": skillName})
	if err != nil {
		t.Fatal(err)
	}

	ctxA := WithTurnState(context.Background(), &TurnState{
		SkillDirs: []string{dirA},
		failures:  &turnFailureState{},
	})
	ctxB := WithTurnState(context.Background(), &TurnState{
		SkillDirs: []string{dirB},
		failures:  &turnFailureState{},
	})

	gotA, err := r.GetFunc("load_skill")(ctxA, args)
	if err != nil {
		t.Fatal(err)
	}
	gotB, err := r.GetFunc("load_skill")(ctxB, args)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(gotA, "from A") {
		t.Fatalf("ctxA loaded wrong content: %q", gotA)
	}
	if !strings.Contains(gotB, "from B") {
		t.Fatalf("ctxB loaded wrong content: %q", gotB)
	}
}
