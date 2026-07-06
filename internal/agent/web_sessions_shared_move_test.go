package agent

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/session"
	"github.com/fastclaw-ai/fastclaw/internal/store"
)

// Moving a chat into or out of a shared-workspace project must be
// refused up front (ErrSharedProjectMoveUnsupported) rather than
// silently no-op'ing the workspace move and orphaning the files. See
// the doc comment on ErrSharedProjectMoveUnsupported.
func TestMoveWebChatSessionRefusesSharedProject(t *testing.T) {
	ctx := context.Background()
	st, err := store.NewDBStore("sqlite", "file:"+filepath.Join(t.TempDir(), "move.db"))
	if err != nil {
		t.Fatalf("NewDBStore: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	const (
		userID    = "u-1"
		agentID   = "a-1"
		sharedPid = "p-shared"
		isoPid    = "p-iso"
	)
	if err := st.SaveProject(ctx, &store.ProjectRecord{
		UserID: userID, AgentID: agentID, ID: sharedPid,
		Name: "Shared", WorkspaceMode: store.ProjectWorkspaceModeShared,
	}); err != nil {
		t.Fatalf("SaveProject shared: %v", err)
	}
	if err := st.SaveProject(ctx, &store.ProjectRecord{
		UserID: userID, AgentID: agentID, ID: isoPid,
		Name: "Iso", WorkspaceMode: store.ProjectWorkspaceModeIsolatedSessions,
	}); err != nil {
		t.Fatalf("SaveProject iso: %v", err)
	}

	adapter := session.NewStoreAdapter(st, userID)
	mgr := session.NewManagerWithStoreForUser(t.TempDir(), adapter, userID, agentID)
	ag := &Agent{
		name:        agentID,
		agentID:     agentID,
		ownerUserID: userID,
		sessions:    mgr,
		dataStore:   st,
	}

	// A session already living in the shared project.
	const sharedSession = "s-in-shared"
	if err := adapter.SaveSession(ctx, agentID, sharedSession, "web", "", sharedSession, sharedPid, nil); err != nil {
		t.Fatalf("SaveSession shared: %v", err)
	}
	// A loose session (destination = shared project).
	const looseSession = "s-loose"
	if err := adapter.SaveSession(ctx, agentID, looseSession, "web", "", looseSession, "", nil); err != nil {
		t.Fatalf("SaveSession loose: %v", err)
	}

	cases := []struct {
		name      string
		sessionID string
		toProject string
	}{
		{"out of shared -> loose", sharedSession, ""},
		{"out of shared -> isolated", sharedSession, isoPid},
		{"loose -> into shared", looseSession, sharedPid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ag.MoveWebChatSession(ctx, tc.sessionID, tc.toProject)
			if !errors.Is(err, ErrSharedProjectMoveUnsupported) {
				t.Fatalf("MoveWebChatSession err = %v, want ErrSharedProjectMoveUnsupported", err)
			}
			// The session's project_id must be untouched.
			got := ag.sessions.LookupSessionProject(tc.sessionID)
			want := sharedPid
			if tc.sessionID == looseSession {
				want = ""
			}
			if got != want {
				t.Fatalf("project_id after refused move = %q, want %q", got, want)
			}
		})
	}
}

// A move that doesn't touch any shared project still succeeds
// (loose -> isolated), confirming the guard is scoped to shared only.
func TestMoveWebChatSessionAllowsNonSharedMove(t *testing.T) {
	ctx := context.Background()
	st, err := store.NewDBStore("sqlite", "file:"+filepath.Join(t.TempDir(), "move.db"))
	if err != nil {
		t.Fatalf("NewDBStore: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	const (
		userID  = "u-1"
		agentID = "a-1"
		isoPid  = "p-iso"
	)
	if err := st.SaveProject(ctx, &store.ProjectRecord{
		UserID: userID, AgentID: agentID, ID: isoPid,
		Name: "Iso", WorkspaceMode: store.ProjectWorkspaceModeIsolatedSessions,
	}); err != nil {
		t.Fatalf("SaveProject iso: %v", err)
	}

	adapter := session.NewStoreAdapter(st, userID)
	mgr := session.NewManagerWithStoreForUser(t.TempDir(), adapter, userID, agentID)
	ag := &Agent{
		name:        agentID,
		agentID:     agentID,
		ownerUserID: userID,
		sessions:    mgr,
		dataStore:   st,
	}

	const looseSession = "s-loose"
	if err := adapter.SaveSession(ctx, agentID, looseSession, "web", "", looseSession, "", nil); err != nil {
		t.Fatalf("SaveSession loose: %v", err)
	}

	if err := ag.MoveWebChatSession(ctx, looseSession, isoPid); err != nil {
		t.Fatalf("MoveWebChatSession (loose->iso) err = %v, want nil", err)
	}
	if got := ag.sessions.LookupSessionProject(looseSession); got != isoPid {
		t.Fatalf("project_id after move = %q, want %q", got, isoPid)
	}
}
