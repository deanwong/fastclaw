package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/agent/tools"
	"github.com/fastclaw-ai/fastclaw/internal/config"
	"github.com/fastclaw-ai/fastclaw/internal/provider"
	"github.com/fastclaw-ai/fastclaw/internal/store"
	"github.com/fastclaw-ai/fastclaw/internal/workspace"
)

type subagentTestProvider struct {
	t      *testing.T
	chatFn func(call int, messages []provider.Message, toolDefs []provider.Tool) (*provider.Response, error)
	calls  int
}

func (p *subagentTestProvider) Chat(_ context.Context, messages []provider.Message, toolDefs []provider.Tool, _ string, _ int, _ float64) (*provider.Response, error) {
	p.calls++
	return p.chatFn(p.calls, messages, toolDefs)
}

func (p *subagentTestProvider) ChatStream(context.Context, []provider.Message, []provider.Tool, string, int, float64) (*provider.StreamReader, error) {
	return nil, fmt.Errorf("unexpected ChatStream call in subagent test")
}

func newSubagentTestAgent(t *testing.T, prov provider.Provider) *Agent {
	t.Helper()
	return NewAgent(config.ResolvedAgent{
		ID:        "agent-a",
		UserID:    "owner-user",
		Home:      t.TempDir(),
		Workspace: t.TempDir(),
		Model:     "test/model",
	}, prov, nil, t.TempDir())
}

func TestRunSubagentInheritsParentTurnState(t *testing.T) {
	capturedCh := make(chan *tools.TurnState, 1)
	prov := &subagentTestProvider{
		t: t,
		chatFn: func(call int, messages []provider.Message, toolDefs []provider.Tool) (*provider.Response, error) {
			switch call {
			case 1:
				return &provider.Response{
					ToolCalls: []provider.ToolCall{{
						ID:   "tc-capture",
						Type: "function",
						Function: provider.FunctionCall{
							Name:      "capture_turn_state",
							Arguments: `{}`,
						},
					}},
				}, nil
			case 2:
				if len(messages) == 0 || messages[len(messages)-1].Role != "tool" {
					t.Fatalf("second subagent chat missing tool result: %#v", messages)
				}
				return &provider.Response{Content: "done"}, nil
			default:
				t.Fatalf("unexpected Chat call %d", call)
				return nil, nil
			}
		},
	}
	ag := newSubagentTestAgent(t, prov)
	ag.ToolRegistry().Register("capture_turn_state", "test helper", map[string]any{
		"type":       "object",
		"properties": map[string]any{},
	}, func(ctx context.Context, _ json.RawMessage) (string, error) {
		ts := tools.TurnStateFromContext(ctx)
		if ts == nil {
			return "", fmt.Errorf("missing turn state")
		}
		clone := *ts
		clone.SkillDirs = append([]string(nil), ts.SkillDirs...)
		capturedCh <- &clone
		return "ok", nil
	})

	parentTurn := &tools.TurnState{
		SessionID:          "session-1",
		ProjectID:          "project-1",
		MessageChannel:     "telegram",
		MessageChatID:      "chat-1",
		GoalSessionKey:     "goal-1",
		ChatterUserID:      "chatter-1",
		EnterpriseIdentity: tools.EnterpriseIdentityContext{Resolved: true, Found: true, Provider: "corp_gateway", ExternalID: "W-1"},
		CallerIsAdmin:      true,
		WorkingDir:         t.TempDir(),
		SkillDirs:          []string{"/skills/one", "/skills/two"},
		SkillsSummary:      "skill summary",
	}
	ctx := tools.WithTurnState(context.Background(), parentTurn)

	out, err := ag.runSubagentLoop(ctx, "capture state", 2)
	if err != nil {
		t.Fatalf("runSubagentLoop: %v", err)
	}
	if out != "done" {
		t.Fatalf("final output = %q, want done", out)
	}

	var got *tools.TurnState
	select {
	case got = <-capturedCh:
	default:
		t.Fatal("capture_turn_state tool did not run")
	}
	if got.SessionID != parentTurn.SessionID {
		t.Fatalf("sessionID = %q, want %q", got.SessionID, parentTurn.SessionID)
	}
	if got.ProjectID != parentTurn.ProjectID {
		t.Fatalf("projectID = %q, want %q", got.ProjectID, parentTurn.ProjectID)
	}
	if got.MessageChannel != parentTurn.MessageChannel {
		t.Fatalf("messageChannel = %q, want %q", got.MessageChannel, parentTurn.MessageChannel)
	}
	if got.MessageChatID != parentTurn.MessageChatID {
		t.Fatalf("messageChatID = %q, want %q", got.MessageChatID, parentTurn.MessageChatID)
	}
	if got.GoalSessionKey != parentTurn.GoalSessionKey {
		t.Fatalf("goalSessionKey = %q, want %q", got.GoalSessionKey, parentTurn.GoalSessionKey)
	}
	if got.ChatterUserID != parentTurn.ChatterUserID {
		t.Fatalf("chatterUserID = %q, want %q", got.ChatterUserID, parentTurn.ChatterUserID)
	}
	if got.EnterpriseIdentity != parentTurn.EnterpriseIdentity {
		t.Fatalf("enterpriseIdentity = %#v, want %#v", got.EnterpriseIdentity, parentTurn.EnterpriseIdentity)
	}
	if got.CallerIsAdmin != parentTurn.CallerIsAdmin {
		t.Fatalf("callerIsAdmin = %v, want %v", got.CallerIsAdmin, parentTurn.CallerIsAdmin)
	}
	if got.WorkingDir != parentTurn.WorkingDir {
		t.Fatalf("workingDir = %q, want %q", got.WorkingDir, parentTurn.WorkingDir)
	}
	if strings.Join(got.SkillDirs, ",") != strings.Join(parentTurn.SkillDirs, ",") {
		t.Fatalf("skillDirs = %#v, want %#v", got.SkillDirs, parentTurn.SkillDirs)
	}
	if got.SkillsSummary != parentTurn.SkillsSummary {
		t.Fatalf("skillsSummary = %q, want %q", got.SkillsSummary, parentTurn.SkillsSummary)
	}
}

func TestRunSubagentReadFileUsesParentWorkspaceScope(t *testing.T) {
	prov := &subagentTestProvider{
		t: t,
		chatFn: func(call int, messages []provider.Message, toolDefs []provider.Tool) (*provider.Response, error) {
			switch call {
			case 1:
				return &provider.Response{
					ToolCalls: []provider.ToolCall{{
						ID:   "tc-read",
						Type: "function",
						Function: provider.FunctionCall{
							Name:      "read_file",
							Arguments: `{"path":"report.md"}`,
						},
					}},
				}, nil
			case 2:
				if len(messages) == 0 || messages[len(messages)-1].Role != "tool" {
					t.Fatalf("second subagent chat missing tool result: %#v", messages)
				}
				return &provider.Response{Content: messages[len(messages)-1].Content}, nil
			default:
				t.Fatalf("unexpected Chat call %d", call)
				return nil, nil
			}
		},
	}
	ag := newSubagentTestAgent(t, prov)
	ws := openTestWorkspaceStore(t)
	ag.ToolRegistry().SetWorkspaceStore(ws, ag.Name())

	putWorkspaceText(t, ws, ag.Name(), "", "", "report.md", "agent-root")
	putWorkspaceText(t, ws, ag.Name(), "project-1", "session-1", "report.md", "project-session")

	ctx := tools.WithTurnState(context.Background(), &tools.TurnState{
		SessionID: "session-1",
		ProjectID: "project-1",
	})
	out, err := ag.runSubagentLoop(ctx, "read scoped file", 2)
	if err != nil {
		t.Fatalf("runSubagentLoop: %v", err)
	}
	if out != "project-session" {
		t.Fatalf("subagent read %q, want project-session", out)
	}
}

func TestRunSubagentTimeoutEmitsTerminationEvent(t *testing.T) {
	prov := &subagentTestProvider{
		t: t,
		chatFn: func(call int, messages []provider.Message, toolDefs []provider.Tool) (*provider.Response, error) {
			return nil, context.DeadlineExceeded
		},
	}
	ag := newSubagentTestAgent(t, prov)
	db := openTestAgentDB(t)
	ctx := ContextWithStream(context.Background(), nil, db, nil, "user-1", ag.Name(), "session-1")

	_, err := ag.runSubagentLoop(ctx, "timeout task", 2)
	if err == nil {
		t.Fatal("expected timeout error")
	}

	events, err := db.ListSessionEventsSince(context.Background(), "user-1", ag.Name(), "session-1", -1)
	if err != nil {
		t.Fatalf("ListSessionEventsSince: %v", err)
	}
	for _, evt := range events {
		if evt.Type == "turn_terminated" && strings.Contains(string(evt.Data), "subagent_timeout") {
			return
		}
	}
	t.Fatalf("subagent_timeout turn_terminated event missing: %#v", events)
}

func TestRunSubagentLoopDetectedEmitsTerminationEvent(t *testing.T) {
	prov := &subagentTestProvider{
		t: t,
		chatFn: func(call int, messages []provider.Message, toolDefs []provider.Tool) (*provider.Response, error) {
			switch call {
			case 1, 2, 3:
				return &provider.Response{ToolCalls: []provider.ToolCall{{
					ID:   fmt.Sprintf("tc-%d", call),
					Type: "function",
					Function: provider.FunctionCall{
						Name:      "read_file",
						Arguments: `{"path":"missing.txt"}`,
					},
				}}}, nil
			case 4:
				return &provider.Response{Content: "loop recovery summary"}, nil
			default:
				t.Fatalf("unexpected Chat call %d", call)
				return nil, nil
			}
		},
	}
	ag := newSubagentTestAgent(t, prov)
	db := openTestAgentDB(t)
	ctx := ContextWithStream(context.Background(), nil, db, nil, "user-1", ag.Name(), "session-1")

	out, err := ag.runSubagentLoop(ctx, "loop task", 5)
	if err != nil {
		t.Fatalf("runSubagentLoop: %v", err)
	}
	if out == "" {
		t.Fatal("expected loop recovery output")
	}

	events, err := db.ListSessionEventsSince(context.Background(), "user-1", ag.Name(), "session-1", -1)
	if err != nil {
		t.Fatalf("ListSessionEventsSince: %v", err)
	}
	for _, evt := range events {
		if evt.Type == "turn_terminated" && strings.Contains(string(evt.Data), "loop_detected") {
			return
		}
	}
	t.Fatalf("loop_detected turn_terminated event missing: %#v", events)
}

func putWorkspaceText(t *testing.T, ws workspace.Store, agentID, projectID, sessionID, path, content string) {
	t.Helper()
	if err := ws.Put(context.Background(), agentID, projectID, sessionID, path,
		strings.NewReader(content), int64(len(content)), "text/plain"); err != nil {
		t.Fatalf("workspace put %s (%s/%s): %v", path, projectID, sessionID, err)
	}
	rc, err := ws.Get(context.Background(), agentID, projectID, sessionID, path)
	if err != nil {
		t.Fatalf("workspace get %s (%s/%s): %v", path, projectID, sessionID, err)
	}
	defer rc.Close()
	data, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("workspace readback %s (%s/%s): %v", path, projectID, sessionID, err)
	}
	if string(data) != content {
		t.Fatalf("workspace content = %q, want %q", string(data), content)
	}
}

func openTestWorkspaceStore(t *testing.T) workspace.Store {
	t.Helper()
	root := t.TempDir()
	st, err := store.NewDBStore("sqlite", "file:"+filepath.Join(root, "workspace.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(context.Background()); err != nil {
		t.Fatalf("migrate store: %v", err)
	}
	rt, err := workspace.NewRuntime(st, workspace.NewLocalBlobStore(filepath.Join(root, "blobs")), filepath.Join(root, "materialized"))
	if err != nil {
		t.Fatalf("open workspace runtime: %v", err)
	}
	t.Cleanup(rt.Close)
	return rt.Store
}

func openTestAgentDB(t *testing.T) *store.DBStore {
	t.Helper()
	root := t.TempDir()
	st, err := store.NewDBStore("sqlite", "file:"+filepath.Join(root, "agent.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	if err := st.Migrate(context.Background()); err != nil {
		t.Fatalf("migrate store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}
