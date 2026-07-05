package session

import (
	"context"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/provider"
)

// lruStore records which keys were loaded from the store so a test can prove a
// session was evicted and then rehydrated (a second GetSession for the same
// key after eviction).
type lruStore struct {
	noopSessionStore
	// perKey holds archived messages keyed by session key so a rehydrate
	// returns the same history the session had before eviction.
	perKey map[string][]provider.Message
	loads  map[string]int
}

func newLRUStore() *lruStore {
	return &lruStore{perKey: map[string][]provider.Message{}, loads: map[string]int{}}
}

func (s *lruStore) GetSession(_ context.Context, _ string, key string) ([]provider.Message, error) {
	s.loads[key]++
	return append([]provider.Message(nil), s.perKey[key]...), nil
}

func (s *lruStore) AppendMessage(_ context.Context, _, key string, msg provider.Message) error {
	s.perKey[key] = append(s.perKey[key], msg)
	return nil
}

func residentCount(m *Manager) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.sessions)
}

func isResident(m *Manager, key string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.sessions[key]
	return ok
}

// TestLRUEvictsColdestOverCapacity: with a cap of 2, touching a third session
// evicts the least-recently-used one.
func TestLRUEvictsColdestOverCapacity(t *testing.T) {
	mgr := NewManagerWithStoreForUser(t.TempDir(), newLRUStore(), "u", "a")
	mgr.maxSessions = 2

	mgr.GetByKey("s1")
	mgr.GetByKey("s2")
	if residentCount(mgr) != 2 {
		t.Fatalf("resident = %d, want 2", residentCount(mgr))
	}

	mgr.GetByKey("s3") // over cap → evict coldest (s1)
	if residentCount(mgr) != 2 {
		t.Fatalf("resident = %d, want 2 after eviction", residentCount(mgr))
	}
	if isResident(mgr, "s1") {
		t.Error("s1 should have been evicted (least recently used)")
	}
	if !isResident(mgr, "s2") || !isResident(mgr, "s3") {
		t.Error("s2 and s3 should still be resident")
	}
}

// TestLRUTouchRefreshesOrder: re-accessing a session moves it to the front so a
// subsequent insert evicts a different (now-colder) session.
func TestLRUTouchRefreshesOrder(t *testing.T) {
	mgr := NewManagerWithStoreForUser(t.TempDir(), newLRUStore(), "u", "a")
	mgr.maxSessions = 2

	mgr.GetByKey("s1")
	mgr.GetByKey("s2")
	mgr.GetByKey("s1") // s1 is now most-recently-used; s2 is coldest
	mgr.GetByKey("s3") // over cap → should evict s2, not s1

	if isResident(mgr, "s2") {
		t.Error("s2 should have been evicted after s1 was refreshed")
	}
	if !isResident(mgr, "s1") {
		t.Error("s1 should survive — it was re-accessed")
	}
}

// TestLRUNeverEvictsActiveTurn: a session with an in-flight turn is skipped by
// eviction even when it's the coldest, so a running turn's Session pointer is
// never split-brained.
func TestLRUNeverEvictsActiveTurn(t *testing.T) {
	mgr := NewManagerWithStoreForUser(t.TempDir(), newLRUStore(), "u", "a")
	mgr.maxSessions = 2

	active := mgr.GetByKey("busy") // coldest, but we'll mark it active
	active.BeginTurn()
	defer active.EndTurn()

	mgr.GetByKey("s2")
	mgr.GetByKey("s3") // over cap; coldest is "busy" but it's active → skip it

	if !isResident(mgr, "busy") {
		t.Error("active session must never be evicted")
	}
	// s2 (next-coldest, idle) should be the victim instead.
	if isResident(mgr, "s2") {
		t.Error("expected the idle next-coldest session (s2) to be evicted")
	}
}

// TestLRURehydratesAfterEviction: an evicted session's history is reloaded from
// the store on next access (a second GetSession call for that key).
func TestLRURehydratesAfterEviction(t *testing.T) {
	st := newLRUStore()
	mgr := NewManagerWithStoreForUser(t.TempDir(), st, "u", "a")
	mgr.maxSessions = 1

	s1 := mgr.GetByKey("s1")
	s1.Append(provider.Message{Role: "user", Content: "remember me"})

	mgr.GetByKey("s2") // over cap → evict s1
	if isResident(mgr, "s1") {
		t.Fatal("s1 should have been evicted")
	}

	loadsBefore := st.loads["s1"]
	s1b := mgr.GetByKey("s1") // rehydrate from store
	if st.loads["s1"] <= loadsBefore {
		t.Error("expected a store reload (GetSession) on rehydrate")
	}
	if got := s1b.GetMessages(); len(got) != 1 || got[0].Content != "remember me" {
		t.Errorf("rehydrated history = %+v, want the archived message", got)
	}
}
