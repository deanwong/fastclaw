package agent

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/agent/sandboxtokens"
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
	client, err := sandboxtokens.NewUnitClient(config.UnitTokenCfg{
		Enabled:         true,
		Endpoint:        "http://127.0.0.1:1",
		PermissionSetID: "153",
		ScenarioKey:     "sk-123abc",
	})
	if err != nil {
		t.Fatalf("NewUnitClient: %v", err)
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
	client, err := sandboxtokens.NewHTSkillClient(config.HTSkillTokenCfg{Enabled: true, ClientID: "CLI"})
	if err != nil {
		t.Fatalf("NewHTSkillClient: %v", err)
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

func TestSandboxProvisionEnvFetchesTokensConcurrently(t *testing.T) {
	started := make(chan string, 2)
	release := make(chan struct{})
	unitClient := &fakeTokenClient{
		name:    "unit",
		envKey:  "UNIT_TOKEN",
		token:   "unit-token",
		started: started,
		release: release,
	}
	htClient := &fakeTokenClient{
		name:    "htskill",
		envKey:  "HTSKILL_TOKEN",
		token:   "htskill-token",
		started: started,
		release: release,
	}
	ag := &Agent{
		name:               "agent-1",
		unitTokenClient:    unitClient,
		htSkillTokenClient: htClient,
		enterpriseIdentityResolver: func(context.Context, string) (tools.EnterpriseIdentityContext, error) {
			return tools.EnterpriseIdentityContext{
				Found:      true,
				Provider:   "corp_gateway",
				ExternalID: "W001",
			}, nil
		},
	}
	baseCtx := tools.WithTurnState(context.Background(), &tools.TurnState{ChatterUserID: "u-001"})

	done := make(chan context.Context, 1)
	go func() {
		done <- ag.withSandboxProvisionEnv(baseCtx, "s-123")
	}()

	ctx := <-done
	select {
	case <-started:
		t.Fatal("token request started before sandbox provision env was resolved")
	default:
	}

	resolvedCh := make(chan map[string]string, 1)
	go func() {
		resolvedCh <- sandbox.ProvisionEnvFromContext(ctx)
	}()

	waitStarted(t, started)
	waitStarted(t, started)
	close(release)

	resolved := <-resolvedCh
	if got := resolved["UNIT_TOKEN"]; got != "unit-token" {
		t.Fatalf("UNIT_TOKEN = %q", got)
	}
	if got := resolved["HTSKILL_TOKEN"]; got != "htskill-token" {
		t.Fatalf("HTSKILL_TOKEN = %q", got)
	}
	if got := unitClient.calls.Load(); got != 1 {
		t.Fatalf("unit token calls = %d, want 1", got)
	}
	if got := htClient.calls.Load(); got != 1 {
		t.Fatalf("htskill token calls = %d, want 1", got)
	}
}

func TestSandboxProvisionEnvKeepsSuccessfulTokenWhenPeerFails(t *testing.T) {
	ag := &Agent{
		name: "agent-1",
		unitTokenClient: &fakeTokenClient{
			envKey: "UNIT_TOKEN",
			token:  "unit-token",
		},
		htSkillTokenClient: &fakeTokenClient{
			envKey: "HTSKILL_TOKEN",
			err:    errors.New("boom"),
		},
		enterpriseIdentityResolver: func(context.Context, string) (tools.EnterpriseIdentityContext, error) {
			return tools.EnterpriseIdentityContext{
				Found:      true,
				Provider:   "corp_gateway",
				ExternalID: "W001",
			}, nil
		},
	}
	baseCtx := tools.WithTurnState(context.Background(), &tools.TurnState{ChatterUserID: "u-001"})

	ctx := ag.withSandboxProvisionEnv(baseCtx, "s-123")
	env := sandbox.ProvisionEnvFromContext(ctx)
	if got := env["UNIT_TOKEN"]; got != "unit-token" {
		t.Fatalf("UNIT_TOKEN = %q", got)
	}
	if _, ok := env["HTSKILL_TOKEN"]; ok {
		t.Fatal("unexpected HTSKILL_TOKEN after token error")
	}
}

func TestBindSessionDoesNotFetchSandboxTokensWhenExecutorIsReused(t *testing.T) {
	client := &fakeTokenClient{
		envKey: "UNIT_TOKEN",
		token:  "unit-token",
	}
	pool := &fakeExecutorPool{executor: &fakeExecutor{}}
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
		t.Fatal("expected sandbox executor to be bound")
	}
	if got := client.calls.Load(); got != 0 {
		t.Fatalf("token calls after bindSession = %d, want 0", got)
	}
	if _, err := ts.Executor.Exec(context.Background(), "echo hi", time.Second); err != nil {
		t.Fatalf("exec: %v", err)
	}
	if got := client.calls.Load(); got != 0 {
		t.Fatalf("token calls after reused executor exec = %d, want 0", got)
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

type fakeTokenClient struct {
	name    string
	envKey  string
	token   string
	err     error
	started chan<- string
	release <-chan struct{}
	calls   atomic.Int32
}

func (c *fakeTokenClient) EnvKey() string {
	return c.envKey
}

func (c *fakeTokenClient) Token(_ context.Context, _ string) (string, error) {
	c.calls.Add(1)
	if c.started != nil {
		c.started <- c.name
	}
	if c.release != nil {
		<-c.release
	}
	return c.token, c.err
}

func waitStarted(t *testing.T, started <-chan string) {
	t.Helper()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("token request did not start")
	}
}
