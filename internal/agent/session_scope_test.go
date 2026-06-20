package agent

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/agent/tools"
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

type sessionScopeStore struct {
	localSessionID string
}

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
