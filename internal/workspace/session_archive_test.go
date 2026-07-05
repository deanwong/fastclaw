package workspace

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/config"
	"github.com/fastclaw-ai/fastclaw/internal/store"
)

func TestSessionArchiveManagerArchivesAndRestoresDirectFSSession(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	db := openRuntimeTestDB(t, root)
	direct, err := NewDirectFSStore(filepath.Join(root, "directfs"))
	if err != nil {
		t.Fatalf("NewDirectFSStore: %v", err)
	}
	blobStore := NewLocalBlobStore(filepath.Join(root, "archives"))
	mgr := NewSessionArchiveManager(SessionArchiveOptions{
		Config:        config.SessionArchiveCfg{Enabled: true, IdleDays: 7},
		WorkspaceRoot: "directfs/workspaces",
		Store:         db,
		Scoper:        direct,
		BlobStore:     blobStore,
		Bucket:        "bucket",
	})

	candidate := store.SessionArchiveCandidate{
		UserID:       "u-1",
		AgentID:      "agt",
		SessionID:    "session/raw",
		LastActiveAt: time.Now().Add(-8 * 24 * time.Hour),
	}
	if err := direct.Put(ctx, "agt", "", candidate.SessionID, "notes/a.txt", strings.NewReader("v1"), 2, "text/plain"); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if err := mgr.ArchiveSession(ctx, candidate); err != nil {
		t.Fatalf("ArchiveSession: %v", err)
	}
	if _, err := direct.Get(ctx, "agt", "", candidate.SessionID, "notes/a.txt"); err == nil {
		t.Fatal("DirectFS file still exists after archive cleanup")
	}
	rec, err := db.GetSessionArchive(ctx, candidate.UserID, candidate.AgentID, candidate.SessionID)
	if err != nil {
		t.Fatalf("GetSessionArchive: %v", err)
	}
	wantKey := ArchiveObjectKey("directfs/workspaces", candidate.UserID, "agt", candidate.SessionID)
	if rec.ArchiveStatus != store.SessionArchiveStatusArchived || rec.ArchiveKey != wantKey {
		t.Fatalf("archive record = %+v", rec)
	}
	if rec.ArchiveSizeBytes <= 0 || rec.ArchiveSHA256 == "" || rec.ArchivedAt == nil {
		t.Fatalf("archive metadata incomplete: %+v", rec)
	}

	if err := direct.Put(ctx, "agt", "", candidate.SessionID, "notes/a.txt", strings.NewReader("old"), 3, "text/plain"); err != nil {
		t.Fatalf("seed stale file: %v", err)
	}
	if err := mgr.RestoreOnAccess(ctx, candidate.UserID, "agt", "", candidate.SessionID); err != nil {
		t.Fatalf("RestoreOnAccess: %v", err)
	}
	if got := readStoreObject(t, ctx, direct, "agt", "", candidate.SessionID, "notes/a.txt"); got != "v1" {
		t.Fatalf("restored file = %q, want v1", got)
	}
	rec, err = db.GetSessionArchive(ctx, candidate.UserID, candidate.AgentID, candidate.SessionID)
	if err != nil {
		t.Fatalf("GetSessionArchive after restore: %v", err)
	}
	if rec.ArchiveStatus != store.SessionArchiveStatusActive || rec.RestoredAt == nil {
		t.Fatalf("restore record = %+v", rec)
	}
}

func TestSessionArchiveManagerDisabledShortCircuits(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	db := openRuntimeTestDB(t, root)
	direct, err := NewDirectFSStore(filepath.Join(root, "directfs"))
	if err != nil {
		t.Fatalf("NewDirectFSStore: %v", err)
	}
	mgr := NewSessionArchiveManager(SessionArchiveOptions{
		Config:        config.SessionArchiveCfg{Enabled: false, IdleDays: 7},
		WorkspaceRoot: "directfs/workspaces",
		Store:         db,
		Scoper:        direct,
		BlobStore:     NewLocalBlobStore(filepath.Join(root, "archives")),
	})
	n, err := mgr.ArchiveIdleSessions(ctx, 10)
	if err != nil {
		t.Fatalf("ArchiveIdleSessions disabled: %v", err)
	}
	if n != 0 {
		t.Fatalf("disabled archived %d sessions", n)
	}
	if err := mgr.RestoreOnAccess(ctx, "u-1", "agt", "", "s-1"); err != nil {
		t.Fatalf("RestoreOnAccess disabled: %v", err)
	}
}

func TestSessionArchiveIdentityIncludesUserAndAgent(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	db := openRuntimeTestDB(t, root)
	direct, err := NewDirectFSStore(filepath.Join(root, "directfs"))
	if err != nil {
		t.Fatalf("NewDirectFSStore: %v", err)
	}
	mgr := NewSessionArchiveManager(SessionArchiveOptions{
		Config:        config.SessionArchiveCfg{Enabled: true, IdleDays: 7},
		WorkspaceRoot: "directfs/workspaces",
		Store:         db,
		Scoper:        direct,
		BlobStore:     NewLocalBlobStore(filepath.Join(root, "archives")),
	})

	sessionID := "client-supplied"
	left := store.SessionArchiveCandidate{UserID: "u-1", AgentID: "agt-1", SessionID: sessionID, LastActiveAt: time.Now().Add(-8 * 24 * time.Hour)}
	right := store.SessionArchiveCandidate{UserID: "u-2", AgentID: "agt-2", SessionID: sessionID, LastActiveAt: time.Now().Add(-8 * 24 * time.Hour)}
	if err := direct.Put(ctx, left.AgentID, "", left.SessionID, "a.txt", strings.NewReader("left"), 4, "text/plain"); err != nil {
		t.Fatalf("put left: %v", err)
	}
	if err := direct.Put(ctx, right.AgentID, "", right.SessionID, "a.txt", strings.NewReader("right"), 5, "text/plain"); err != nil {
		t.Fatalf("put right: %v", err)
	}
	if err := mgr.ArchiveSession(ctx, left); err != nil {
		t.Fatalf("archive left: %v", err)
	}
	if err := mgr.ArchiveSession(ctx, right); err != nil {
		t.Fatalf("archive right: %v", err)
	}

	for _, c := range []store.SessionArchiveCandidate{left, right} {
		rec, err := db.GetSessionArchive(ctx, c.UserID, c.AgentID, c.SessionID)
		if err != nil {
			t.Fatalf("GetSessionArchive(%s,%s): %v", c.UserID, c.AgentID, err)
		}
		if rec.UserID != c.UserID || rec.AgentID != c.AgentID || rec.SessionID != c.SessionID {
			t.Fatalf("archive identity drift: got %+v want %+v", rec, c)
		}
	}
}

func TestSessionArchiveRestoreFailureKeepsArchived(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	db := openRuntimeTestDB(t, root)
	direct, err := NewDirectFSStore(filepath.Join(root, "directfs"))
	if err != nil {
		t.Fatalf("NewDirectFSStore: %v", err)
	}
	blobStore := NewLocalBlobStore(filepath.Join(root, "archives"))
	mgr := NewSessionArchiveManager(SessionArchiveOptions{
		Config:        config.SessionArchiveCfg{Enabled: true, IdleDays: 7},
		WorkspaceRoot: "directfs/workspaces",
		Store:         db,
		Scoper:        direct,
		BlobStore:     blobStore,
	})
	c := store.SessionArchiveCandidate{UserID: "u-1", AgentID: "agt", SessionID: "s-restore-fail", LastActiveAt: time.Now().Add(-8 * 24 * time.Hour)}
	if err := direct.Put(ctx, c.AgentID, "", c.SessionID, "a.txt", strings.NewReader("v1"), 2, "text/plain"); err != nil {
		t.Fatalf("put: %v", err)
	}
	if err := mgr.ArchiveSession(ctx, c); err != nil {
		t.Fatalf("archive: %v", err)
	}
	if err := blobStore.DeleteBlob(ctx, ArchiveObjectKey("directfs/workspaces", c.UserID, c.AgentID, c.SessionID)); err != nil {
		t.Fatalf("delete blob: %v", err)
	}
	if err := mgr.RestoreOnAccess(ctx, c.UserID, c.AgentID, "", c.SessionID); err == nil {
		t.Fatal("RestoreOnAccess succeeded after archive blob removal")
	}
	rec, err := db.GetSessionArchive(ctx, c.UserID, c.AgentID, c.SessionID)
	if err != nil {
		t.Fatalf("GetSessionArchive: %v", err)
	}
	if rec.ArchiveStatus != store.SessionArchiveStatusArchived || rec.ErrorMessage == "" {
		t.Fatalf("restore failure state = %+v, want archived with error", rec)
	}
}

func TestSessionArchiveScannerContinuesAfterCandidateFailure(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	db := openRuntimeTestDB(t, root)
	direct, err := NewDirectFSStore(filepath.Join(root, "directfs"))
	if err != nil {
		t.Fatalf("NewDirectFSStore: %v", err)
	}
	now := time.Now().UTC().Add(-8 * 24 * time.Hour)
	for _, c := range []store.SessionArchiveCandidate{
		{UserID: "u-1", AgentID: "agt", SessionID: "bad", LastActiveAt: now},
		{UserID: "u-1", AgentID: "agt", SessionID: "good", LastActiveAt: now},
	} {
		if err := db.SaveSession(ctx, c.UserID, c.AgentID, c.SessionID, &store.SessionRecord{UpdatedAt: c.LastActiveAt}); err != nil {
			t.Fatalf("SaveSession %s: %v", c.SessionID, err)
		}
		if _, err := db.DB().ExecContext(ctx, `UPDATE sessions SET updated_at = ? WHERE user_id = ? AND agent_id = ? AND session_key = ?`,
			c.LastActiveAt, c.UserID, c.AgentID, c.SessionID); err != nil {
			t.Fatalf("backdate session %s: %v", c.SessionID, err)
		}
	}
	if err := direct.Put(ctx, "agt", "", "good", "a.txt", strings.NewReader("ok"), 2, "text/plain"); err != nil {
		t.Fatalf("put good: %v", err)
	}
	mgr := NewSessionArchiveManager(SessionArchiveOptions{
		Config:        config.SessionArchiveCfg{Enabled: true, IdleDays: 7},
		WorkspaceRoot: "directfs/workspaces",
		Store:         db,
		Scoper:        rejectingSessionScoper{inner: direct, reject: "bad"},
		BlobStore:     NewLocalBlobStore(filepath.Join(root, "archives")),
	})
	done, err := mgr.ArchiveIdleSessions(ctx, 10)
	if err == nil {
		t.Fatal("ArchiveIdleSessions returned nil error despite rejected candidate")
	}
	if done != 1 {
		t.Fatalf("ArchiveIdleSessions archived %d good sessions, want 1", done)
	}
	if _, err := db.GetSessionArchive(ctx, "u-1", "agt", "good"); err != nil {
		t.Fatalf("good session was not archived: %v", err)
	}
}

func TestArchiveObjectKeyUsesLogicalPrefixForWorkspaceRoot(t *testing.T) {
	for _, root := range []string{
		"/home/dean/.fastclaw/workspace-store",
		"home/dean/.fastclaw/workspace-store",
		"directfs/workspaces",
	} {
		got := ArchiveObjectKey(root, "u-1", "agt", "s-1")
		want := filepath.Base(filepath.Clean(strings.Trim(root, "/"))) + "/u-1/agt/sessions/s-1.tar.gz"
		if got != want {
			t.Fatalf("ArchiveObjectKey(%q) = %q, want %q", root, got, want)
		}
	}
}

type rejectingSessionScoper struct {
	inner  SessionScoper
	reject string
}

func (s rejectingSessionScoper) SessionScopeDir(agentID, projectID, sessionID string) (string, bool) {
	if sessionID == s.reject {
		return "", false
	}
	if s.inner == nil {
		return "", false
	}
	return s.inner.SessionScopeDir(agentID, projectID, sessionID)
}
