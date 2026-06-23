package agent

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/agent/tools"
	"github.com/fastclaw-ai/fastclaw/internal/config"
	"github.com/fastclaw-ai/fastclaw/internal/sandbox"
	"github.com/fastclaw-ai/fastclaw/internal/workspace"
)

func TestBindSessionUsesSessionKeyForWorkspaceAndChatIDForRouting(t *testing.T) {
	store := &sessionScopeStore{}
	ag := &Agent{
		name:           "agent-1",
		agentID:        "agent-1",
		workspacePath:  t.TempDir(),
		workspaceStore: store,
	}

	ts := ag.bindSession(context.Background(), &tools.TurnState{}, "wecom", "WangDing", "s-123", "")

	if ts.SessionID != "s-123" {
		t.Fatalf("SessionID = %q, want session_key", ts.SessionID)
	}
	if ts.MessageChatID != "WangDing" {
		t.Fatalf("MessageChatID = %q, want platform chat_id", ts.MessageChatID)
	}
	if store.localSessionID != "s-123" || !strings.HasSuffix(ts.WorkingDir, "s-123") {
		t.Fatalf("workspace scope = %q dir=%q, want session_key", store.localSessionID, ts.WorkingDir)
	}
}

func TestBindSessionContinuesWhenUnitTokenUnavailable(t *testing.T) {
	pool := &fakeExecutorPool{executor: &fakeExecutor{}}
	client, err := newUnitTokenClient(config.UnitTokenCfg{
		Enabled:         true,
		Endpoint:        "http://127.0.0.1:1",
		PermissionSetID: "153",
		ScenarioKey:     "sk-123abc",
	})
	if err != nil {
		t.Fatalf("newUnitTokenClient: %v", err)
	}
	ag := &Agent{
		name:            "agent-1",
		agentID:         "agent-1",
		workspacePath:   t.TempDir(),
		workspaceStore:  &sessionScopeStore{},
		sandboxPool:     pool,
		registry:        tools.NewRegistry("", ""),
		unitTokenClient: client,
		enterpriseIdentityResolver: func(context.Context, string) (tools.EnterpriseIdentityContext, error) {
			return tools.EnterpriseIdentityContext{
				Found:      true,
				Provider:   "corp_gateway",
				ExternalID: "W001",
			}, nil
		},
	}
	ts := ag.bindSession(context.Background(), &tools.TurnState{
		ChatterUserID: "u-001",
	}, "web", "chat-1", "s-123", "")
	if ts.Executor == nil {
		t.Fatal("expected sandbox executor to be bound even when unit token is unavailable")
	}
}

func TestBindSessionContinuesWhenHTSkillTokenUnavailable(t *testing.T) {
	t.Setenv("TALENTS_HUB_SERVER", "http://127.0.0.1:1")
	pool := &fakeExecutorPool{executor: &fakeExecutor{}}
	client, err := newHTSkillTokenClient(config.HTSkillTokenCfg{ClientID: "CLI"})
	if err != nil {
		t.Fatalf("newHTSkillTokenClient: %v", err)
	}
	ag := &Agent{
		name:               "agent-1",
		agentID:            "agent-1",
		workspacePath:      t.TempDir(),
		workspaceStore:     &sessionScopeStore{},
		sandboxPool:        pool,
		registry:           tools.NewRegistry("", ""),
		htSkillTokenClient: client,
		enterpriseIdentityResolver: func(context.Context, string) (tools.EnterpriseIdentityContext, error) {
			return tools.EnterpriseIdentityContext{
				Found:      true,
				Provider:   "corp_gateway",
				ExternalID: "W001",
			}, nil
		},
	}
	ts := ag.bindSession(context.Background(), &tools.TurnState{
		ChatterUserID: "u-001",
	}, "web", "chat-1", "s-123", "")
	if ts.Executor == nil {
		t.Fatal("expected sandbox executor to be bound even when htskill token is unavailable")
	}
}

type sessionScopeStore struct {
	localSessionID string
}

type fakeExecutor struct{}

func (f *fakeExecutor) Exec(context.Context, string, time.Duration) (string, error) { return "", nil }
func (f *fakeExecutor) ReadFile(context.Context, string) (string, error)            { return "", nil }
func (f *fakeExecutor) WriteFile(context.Context, string, string) (string, error)   { return "", nil }
func (f *fakeExecutor) ListDir(context.Context, string) (string, error)             { return "", nil }
func (f *fakeExecutor) Backend() string                                             { return "fake" }
func (f *fakeExecutor) Close() error                                                { return nil }

type fakeExecutorPool struct {
	executor sandbox.Executor
	err      error
}

func (p *fakeExecutorPool) Get(context.Context, string, string, string) (sandbox.Executor, error) {
	if p.err != nil {
		return nil, p.err
	}
	return p.executor, nil
}

func (p *fakeExecutorPool) Release(string, string, string) error { return nil }
func (p *fakeExecutorPool) CloseAll()                            {}
func (p *fakeExecutorPool) Backend() string                      { return "fake" }

func (s *sessionScopeStore) Put(context.Context, string, string, string, string, io.Reader, int64, string) error {
	return nil
}

func (s *sessionScopeStore) Get(context.Context, string, string, string, string) (io.ReadCloser, error) {
	return nil, workspace.ErrNotFound
}

func (s *sessionScopeStore) Stat(context.Context, string, string, string, string) (*workspace.ObjectInfo, error) {
	return nil, workspace.ErrNotFound
}

func (s *sessionScopeStore) List(context.Context, string, string, string) ([]workspace.ObjectInfo, error) {
	return nil, nil
}

func (s *sessionScopeStore) Delete(context.Context, string, string, string, string) error {
	return nil
}

func (s *sessionScopeStore) Move(context.Context, string, string, string, string, string) error {
	return nil
}

func (s *sessionScopeStore) SignedURL(context.Context, string, string, string, string, time.Duration) (string, error) {
	return "", workspace.ErrSignedURLUnsupported
}

func (s *sessionScopeStore) LocalScopeDir(_, _, sessionID string) (string, bool) {
	s.localSessionID = sessionID
	return "/workspace/" + sessionID, true
}
