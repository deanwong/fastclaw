package agent

import (
	"context"
	"testing"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/agent/tools"
	"github.com/fastclaw-ai/fastclaw/internal/sandbox"
)

type subagentFakeExecutor struct{}

func (subagentFakeExecutor) Exec(context.Context, string, time.Duration) (string, error) {
	return "", nil
}

func (subagentFakeExecutor) ReadFile(context.Context, string) (string, error) {
	return "", nil
}

func (subagentFakeExecutor) WriteFile(context.Context, string, string) (string, error) {
	return "", nil
}

func (subagentFakeExecutor) ListDir(context.Context, string) (string, error) {
	return "", nil
}

func (subagentFakeExecutor) Backend() string {
	return "fake"
}

func (subagentFakeExecutor) Close() error {
	return nil
}

func TestSubagentTurnStateInheritsParentScope(t *testing.T) {
	registry := tools.NewRegistry("", "")
	executor := subagentFakeExecutor{}
	parent := registry.NewTurnState()
	parent.SessionID = "session-a"
	parent.ProjectID = "project-a"
	parent.MessageChannel = "web"
	parent.MessageChatID = "chat-a"
	parent.GoalSessionKey = "goal-a"
	parent.ChatterUserID = "user-a"
	parent.CallerIsAdmin = true
	parent.Executor = executor
	parent.SkillDirs = []string{"/skills/a"}
	parent.SkillsSummary = "skills summary"

	ag := &Agent{registry: registry}
	got := ag.subagentTurnStateFromParent(parent)

	if got.SessionID != parent.SessionID ||
		got.ProjectID != parent.ProjectID ||
		got.MessageChannel != parent.MessageChannel ||
		got.MessageChatID != parent.MessageChatID ||
		got.GoalSessionKey != parent.GoalSessionKey ||
		got.ChatterUserID != parent.ChatterUserID ||
		got.CallerIsAdmin != parent.CallerIsAdmin ||
		got.SkillsSummary != parent.SkillsSummary {
		t.Fatalf("subagent turn state did not inherit parent: got=%+v parent=%+v", got, parent)
	}
	if got.Executor == nil {
		t.Fatal("subagent executor was not inherited")
	}
	if got.Executor.(sandbox.Executor).Backend() != "fake" {
		t.Fatalf("subagent executor backend = %q, want fake", got.Executor.Backend())
	}
	if len(got.SkillDirs) != 1 || got.SkillDirs[0] != "/skills/a" {
		t.Fatalf("skill dirs = %#v, want [/skills/a]", got.SkillDirs)
	}
	parent.SkillDirs[0] = "/skills/mutated"
	if got.SkillDirs[0] != "/skills/a" {
		t.Fatalf("subagent skill dirs share parent backing array: %#v", got.SkillDirs)
	}
}
