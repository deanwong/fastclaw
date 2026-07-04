package tools

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/store"
	"github.com/fastclaw-ai/fastclaw/internal/workspace"
)

// TestWorkspaceStoreScope pins the mode-aware scope resolution + /workspace
// mount-root convention that RouteWorkspaceStore now uses. A relative path
// targets the resolved WriteScope (session-private in isolated, project
// root in shared); an absolute /workspace/... path targets the project
// shared root; loose chats (no project) always keep their session scope.
func TestWorkspaceStoreScope(t *testing.T) {
	cases := []struct {
		name    string
		project string
		session string
		mode    string
		path    string
		wantPID string
		wantSID string
	}{
		{"loose relative", "", "s1", "", "report.md", "", "s1"},
		{"loose workspace-abs", "", "s1", "", "/workspace/report.md", "", "s1"},
		{"isolated relative stays private", "p1", "s1", store.ProjectWorkspaceModeIsolatedSessions, "report.md", "p1", "s1"},
		{"isolated workspace-abs hits shared root", "p1", "s1", store.ProjectWorkspaceModeIsolatedSessions, "/workspace/shared.md", "p1", ""},
		{"isolated bare /workspace hits shared root", "p1", "s1", store.ProjectWorkspaceModeIsolatedSessions, "/workspace", "p1", ""},
		{"shared relative collapses to root", "p1", "s1", store.ProjectWorkspaceModeShared, "report.md", "p1", ""},
		{"shared workspace-abs stays root", "p1", "s1", store.ProjectWorkspaceModeShared, "/workspace/report.md", "p1", ""},
		{"empty mode defaults to isolated", "p1", "s1", "", "report.md", "p1", "s1"},
		{"project landing no session", "p1", "", store.ProjectWorkspaceModeIsolatedSessions, "report.md", "p1", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reg := NewRegistry(t.TempDir(), t.TempDir())
			reg.SetWorkspaceStore(newMemoryWorkspaceStore(), "agent-1")
			turn := reg.NewTurnState()
			turn.ProjectID = tc.project
			turn.SessionID = tc.session
			turn.WorkspaceMode = tc.mode
			ctx := WithTurnState(context.Background(), turn)

			gotPID, gotSID := reg.workspaceStoreScope(ctx, tc.path)
			if gotPID != tc.wantPID || gotSID != tc.wantSID {
				t.Fatalf("workspaceStoreScope(%q) = (%q,%q), want (%q,%q)",
					tc.path, gotPID, gotSID, tc.wantPID, tc.wantSID)
			}
		})
	}
}

// TestIsolatedProjectSharedWriteVisibleAcrossSessions proves the bug-#2 fix
// end to end against the real DirectFS store: a file written to the project
// shared root via an absolute /workspace path from one session is readable
// (via a bare relative path) from a different session in the same project,
// while a relative write stays private to its own session.
func TestIsolatedProjectSharedWriteVisibleAcrossSessions(t *testing.T) {
	ctx := context.Background()
	ws, err := workspace.NewDirectFSStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewDirectFSStore: %v", err)
	}

	const (
		agentID = "agent-1"
		project = "p1"
		mode    = store.ProjectWorkspaceModeIsolatedSessions
	)

	writeShared := func(session, path, body string) {
		reg := NewRegistry(t.TempDir(), t.TempDir())
		reg.SetWorkspaceStore(ws, agentID)
		turn := reg.NewTurnState()
		turn.ProjectID = project
		turn.SessionID = session
		turn.WorkspaceMode = mode
		c := WithTurnState(ctx, turn)
		args, _ := json.Marshal(map[string]string{"path": path, "content": body})
		if _, err := reg.GetFunc("write_file")(c, args); err != nil {
			t.Fatalf("write_file %q from %q: %v", path, session, err)
		}
	}
	readFrom := func(session, path string) (string, error) {
		reg := NewRegistry(t.TempDir(), t.TempDir())
		reg.SetWorkspaceStore(ws, agentID)
		turn := reg.NewTurnState()
		turn.ProjectID = project
		turn.SessionID = session
		turn.WorkspaceMode = mode
		c := WithTurnState(ctx, turn)
		args, _ := json.Marshal(map[string]string{"path": path})
		return reg.GetFunc("read_file")(c, args)
	}

	// Session s1 writes a shared file (absolute /workspace path) and a
	// private file (relative path).
	writeShared("s1", "/workspace/shared.md", "hello shared")
	writeShared("s1", "private.md", "hello private")

	// s2 sees the shared file by bare relative name (DirectFS read
	// falls back session→project-root).
	if got, err := readFrom("s2", "shared.md"); err != nil || got != "hello shared" {
		t.Fatalf("read shared.md from s2 = (%q,%v), want (%q,nil)", got, err, "hello shared")
	}

	// s2 does NOT see s1's private file (its own session scope is empty,
	// and there is no such file at the project root).
	if got, err := readFrom("s2", "private.md"); err == nil {
		t.Fatalf("read private.md from s2 unexpectedly succeeded: %q", got)
	}
}

// TestSharedModeWriteFileLandsAtProjectRoot proves that in shared mode a
// bare-relative write_file lands at the project root (visible to other
// sessions), rather than in a hidden per-session subspace.
func TestSharedModeWriteFileLandsAtProjectRoot(t *testing.T) {
	ctx := context.Background()
	ws, err := workspace.NewDirectFSStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewDirectFSStore: %v", err)
	}
	const (
		agentID = "agent-1"
		project = "p1"
		mode    = store.ProjectWorkspaceModeShared
	)

	// s1 writes a relative file in shared mode.
	reg1 := NewRegistry(t.TempDir(), t.TempDir())
	reg1.SetWorkspaceStore(ws, agentID)
	turn1 := reg1.NewTurnState()
	turn1.ProjectID = project
	turn1.SessionID = "s1"
	turn1.WorkspaceMode = mode
	c1 := WithTurnState(ctx, turn1)
	wargs, _ := json.Marshal(map[string]string{"path": "note.md", "content": "shared note"})
	if _, err := reg1.GetFunc("write_file")(c1, wargs); err != nil {
		t.Fatalf("write_file: %v", err)
	}

	// The file lives at the project root, not a session subspace.
	objs, err := ws.List(ctx, agentID, project, "")
	if err != nil {
		t.Fatalf("List project root: %v", err)
	}
	found := false
	for _, o := range objs {
		if o.Path == "note.md" {
			found = true
		}
	}
	if !found {
		t.Fatalf("note.md not at project root; got %v", objs)
	}

	// s2 reads it by relative name.
	reg2 := NewRegistry(t.TempDir(), t.TempDir())
	reg2.SetWorkspaceStore(ws, agentID)
	turn2 := reg2.NewTurnState()
	turn2.ProjectID = project
	turn2.SessionID = "s2"
	turn2.WorkspaceMode = mode
	c2 := WithTurnState(ctx, turn2)
	rargs, _ := json.Marshal(map[string]string{"path": "note.md"})
	got, err := reg2.GetFunc("read_file")(c2, rargs)
	if err != nil || got != "shared note" {
		t.Fatalf("read note.md from s2 = (%q,%v), want (%q,nil)", got, err, "shared note")
	}
}
