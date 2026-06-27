package session

import (
	"context"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/provider"
)

type noopSessionStore struct{}

func (noopSessionStore) GetSession(context.Context, string, string) ([]provider.Message, error) {
	return nil, nil
}
func (noopSessionStore) SaveSession(context.Context, string, string, string, string, string, string, []provider.Message) error {
	return nil
}
func (noopSessionStore) AppendMessage(context.Context, string, string, provider.Message) error {
	return nil
}
func (noopSessionStore) ListMessages(context.Context, string, string) ([]provider.Message, error) {
	return nil, nil
}
func (noopSessionStore) ListWebSessions(context.Context, string) ([]WebSession, error) {
	return nil, nil
}
func (noopSessionStore) LookupSessionOwner(context.Context, string, string) (string, error) {
	return "", nil
}
func (noopSessionStore) DeleteSession(context.Context, string, string) error {
	return nil
}
func (noopSessionStore) RenameSession(context.Context, string, string, string) error {
	return nil
}
func (noopSessionStore) MoveSession(context.Context, string, string, string) error {
	return nil
}
func (noopSessionStore) ResolveActiveSessionKey(context.Context, string, string, string, string) (string, error) {
	return "", nil
}
func (noopSessionStore) LookupSessionTriple(context.Context, string, string) (string, string, string, error) {
	return "", "", "", nil
}
func (noopSessionStore) LookupSessionProject(context.Context, string, string) (string, error) {
	return "", nil
}

func TestNewManagerWithStoreForUserEmptyUserIDDoesNotPanic(t *testing.T) {
	mgr := NewManagerWithStoreForUser(t.TempDir(), noopSessionStore{}, "", "agent-1")
	if mgr == nil {
		t.Fatal("expected manager")
	}
	s := mgr.Get("web", "", "chat-1", "")
	if s == nil {
		t.Fatal("expected session")
	}
	s.Append(provider.Message{Role: "user", Content: "hello"})
	if got := len(s.GetMessages()); got != 1 {
		t.Fatalf("message count = %d, want 1", got)
	}
}

type recordingSessionStore struct {
	noopSessionStore
	saved   []provider.Message
	archive []provider.Message
}

func (s *recordingSessionStore) SaveSession(_ context.Context, _, _, _, _, _, _ string, msgs []provider.Message) error {
	s.saved = append([]provider.Message(nil), msgs...)
	return nil
}

func (s *recordingSessionStore) AppendMessage(_ context.Context, _, _ string, msg provider.Message) error {
	s.archive = append(s.archive, msg)
	return nil
}

func (s *recordingSessionStore) ListMessages(context.Context, string, string) ([]provider.Message, error) {
	return append([]provider.Message(nil), s.archive...), nil
}

func TestResetWithMarkerClearsWorkingSetAndArchivesDivider(t *testing.T) {
	st := &recordingSessionStore{}
	st.saved = nil
	mgr := NewManagerWithStoreForUser(t.TempDir(), st, "user-1", "agent-1")
	sess := mgr.Get("web", "", "s-test", "")

	sess.Append(provider.Message{Role: "user", Content: "old context"})
	sess.Snapshot()
	sess.ResetWithMarker(provider.Message{Role: "system", Content: "Session reset"})

	if got := sess.GetMessages(); len(got) != 0 {
		t.Fatalf("GetMessages after reset len = %d, want 0", len(got))
	}
	if sess.HasSnapshot() {
		t.Fatal("reset should clear undo snapshot")
	}
	if len(st.saved) != 0 {
		t.Fatalf("saved working set len = %d, want 0", len(st.saved))
	}
	if len(st.archive) != 2 {
		t.Fatalf("archive len = %d, want 2", len(st.archive))
	}
	if st.archive[1].Origin != provider.OriginSessionReset {
		t.Fatalf("reset marker origin = %q, want %q", st.archive[1].Origin, provider.OriginSessionReset)
	}
	if st.archive[1].Timestamp == 0 {
		t.Fatal("reset marker timestamp is 0")
	}
}
