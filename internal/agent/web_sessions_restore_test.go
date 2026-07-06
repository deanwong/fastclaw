package agent

import (
	"context"
	"errors"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/provider"
	"github.com/fastclaw-ai/fastclaw/internal/session"
)

type webHistorySessionStore struct {
	msgs map[string][]provider.Message
}

func (s webHistorySessionStore) GetSession(context.Context, string, string) ([]provider.Message, error) {
	return nil, nil
}

func (s webHistorySessionStore) SaveSession(context.Context, string, string, string, string, string, string, []provider.Message) error {
	return nil
}

func (s webHistorySessionStore) AppendMessage(context.Context, string, string, provider.Message) error {
	return nil
}

func (s webHistorySessionStore) ListMessages(_ context.Context, _ string, sessionKey string) ([]provider.Message, error) {
	return append([]provider.Message(nil), s.msgs[sessionKey]...), nil
}

func (s webHistorySessionStore) ListWebSessions(context.Context, string) ([]session.WebSession, error) {
	return nil, nil
}

func (s webHistorySessionStore) DeleteSession(context.Context, string, string) error {
	return nil
}

func (s webHistorySessionStore) RenameSession(context.Context, string, string, string) error {
	return nil
}

func (s webHistorySessionStore) MoveSession(context.Context, string, string, string) error {
	return nil
}

func (s webHistorySessionStore) ResolveActiveSessionKey(context.Context, string, string, string, string) (string, error) {
	return "", nil
}

func (s webHistorySessionStore) LookupSessionTriple(context.Context, string, string) (string, string, string, error) {
	return "", "", "", nil
}

func (s webHistorySessionStore) LookupSessionProject(context.Context, string, string) (string, error) {
	return "", nil
}

type failingArchiveRestorer struct{}

func (failingArchiveRestorer) RestoreOnAccess(context.Context, string, string, string, string) error {
	return errors.New("workspace: object not found")
}

type countingArchiveRestorer struct {
	calls int
}

func (r *countingArchiveRestorer) RestoreOnAccess(context.Context, string, string, string, string) error {
	r.calls++
	return nil
}

func TestWebChatHistoryReportsRestoreErrorWhenAutoRestoreEnabled(t *testing.T) {
	const sessionKey = "s-1"
	st := webHistorySessionStore{
		msgs: map[string][]provider.Message{
			sessionKey: {
				{Role: "user", Content: "hello", Origin: provider.OriginUser},
				{Role: "assistant", Content: "world", Origin: provider.OriginUser},
			},
		},
	}
	mgr := session.NewManagerWithStoreForUser(t.TempDir(), st, "user-1", "agent-1")
	mgr.SetArchiveRestorer(failingArchiveRestorer{})
	ag := &Agent{sessions: mgr}

	got := ag.WebChatHistory(sessionKey)
	if len(got) != 3 {
		t.Fatalf("history len = %d, want 3 (%+v)", len(got), got)
	}
	if got[0]["content"] != "hello" {
		t.Fatalf("first message = %+v", got[0])
	}
	if got[1]["content"] != "world" {
		t.Fatalf("second message = %+v", got[1])
	}
	if got[2]["content"] != "session archive restore failed: workspace: object not found" {
		t.Fatalf("restore error message = %+v", got[2])
	}
}

func TestWebChatHistoryDoesNotRestoreArchivedWorkspaceWhenAutoRestoreDisabled(t *testing.T) {
	const sessionKey = "s-1"
	st := webHistorySessionStore{
		msgs: map[string][]provider.Message{
			sessionKey: {
				{Role: "user", Content: "hello", Origin: provider.OriginUser},
			},
		},
	}
	restorer := &countingArchiveRestorer{}
	mgr := session.NewManagerWithStoreForUser(t.TempDir(), st, "user-1", "agent-1")
	mgr.SetArchiveRestorer(restorer)
	mgr.SetArchiveAutoRestoreOnAccess(false)
	ag := &Agent{sessions: mgr}

	got := ag.WebChatHistory(sessionKey)
	if len(got) != 1 || got[0]["content"] != "hello" {
		t.Fatalf("history = %+v", got)
	}
	if restorer.calls != 0 {
		t.Fatalf("WebChatHistory restored workspace %d times", restorer.calls)
	}
}
