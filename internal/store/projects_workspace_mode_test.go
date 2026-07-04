package store

import (
	"context"
	"testing"
)

func TestProjectWorkspaceModeRoundTrip(t *testing.T) {
	db := openTestDB(t)
	defer db.Close()

	ctx := context.Background()

	// No mode set on insert → defaults to isolated_sessions.
	def := &ProjectRecord{UserID: "u1", AgentID: "a1", ID: "p-default", Name: "Default"}
	if err := db.SaveProject(ctx, def); err != nil {
		t.Fatalf("save default: %v", err)
	}
	got, err := db.GetProject(ctx, "u1", "a1", "p-default")
	if err != nil {
		t.Fatalf("get default: %v", err)
	}
	if got.WorkspaceMode != ProjectWorkspaceModeIsolatedSessions {
		t.Errorf("default mode = %q, want %q", got.WorkspaceMode, ProjectWorkspaceModeIsolatedSessions)
	}

	// Explicit shared mode persists.
	shared := &ProjectRecord{UserID: "u1", AgentID: "a1", ID: "p-shared", Name: "Shared", WorkspaceMode: ProjectWorkspaceModeShared}
	if err := db.SaveProject(ctx, shared); err != nil {
		t.Fatalf("save shared: %v", err)
	}
	got, err = db.GetProject(ctx, "u1", "a1", "p-shared")
	if err != nil {
		t.Fatalf("get shared: %v", err)
	}
	if got.WorkspaceMode != ProjectWorkspaceModeShared {
		t.Errorf("shared mode = %q, want %q", got.WorkspaceMode, ProjectWorkspaceModeShared)
	}

	// Mode is immutable: a later save with a different mode must not
	// flip the stored layout. Only name/description update.
	reedit := &ProjectRecord{UserID: "u1", AgentID: "a1", ID: "p-shared", Name: "Renamed", WorkspaceMode: ProjectWorkspaceModeIsolatedSessions}
	if err := db.SaveProject(ctx, reedit); err != nil {
		t.Fatalf("re-save shared: %v", err)
	}
	got, err = db.GetProject(ctx, "u1", "a1", "p-shared")
	if err != nil {
		t.Fatalf("get after re-save: %v", err)
	}
	if got.WorkspaceMode != ProjectWorkspaceModeShared {
		t.Errorf("mode changed on update: got %q, want immutable %q", got.WorkspaceMode, ProjectWorkspaceModeShared)
	}
	if got.Name != "Renamed" {
		t.Errorf("name did not update: %q", got.Name)
	}

	// ListProjects also surfaces the mode.
	list, err := db.ListProjects(ctx, "u1", "a1")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	modes := map[string]string{}
	for _, p := range list {
		modes[p.ID] = p.WorkspaceMode
	}
	if modes["p-default"] != ProjectWorkspaceModeIsolatedSessions {
		t.Errorf("list default mode = %q", modes["p-default"])
	}
	if modes["p-shared"] != ProjectWorkspaceModeShared {
		t.Errorf("list shared mode = %q", modes["p-shared"])
	}
}
