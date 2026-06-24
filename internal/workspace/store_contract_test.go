package workspace

import (
	"bytes"
	"context"
	"errors"
	"io"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func TestCatalogBackedStoreContract(t *testing.T) {
	runWorkspaceStoreContract(t, func(t *testing.T) Store {
		t.Helper()
		root := t.TempDir()
		db := openRuntimeTestDB(t, root)
		rt, err := NewRuntime(db, NewLocalBlobStore(filepath.Join(root, "blobs")), filepath.Join(root, "materialized"))
		if err != nil {
			t.Fatalf("NewRuntime: %v", err)
		}
		t.Cleanup(rt.Close)
		return rt.Store
	})
}

func TestDirectFSStoreContract(t *testing.T) {
	runWorkspaceStoreContract(t, func(t *testing.T) Store {
		t.Helper()
		ws, err := NewDirectFSStore(filepath.Join(t.TempDir(), "directfs"))
		if err != nil {
			t.Fatalf("NewDirectFSStore: %v", err)
		}
		return ws
	})
}

func runWorkspaceStoreContract(t *testing.T, newStore func(t *testing.T) Store) {
	t.Helper()

	t.Run("put get stat list overwrite delete", func(t *testing.T) {
		ctx := context.Background()
		ws := newStore(t)
		putStoreObject(t, ctx, ws, "agt", "", "s-1", "notes/a.txt", "v1")

		if got := readStoreObject(t, ctx, ws, "agt", "", "s-1", "notes/a.txt"); got != "v1" {
			t.Fatalf("get = %q, want v1", got)
		}
		info, err := ws.Stat(ctx, "agt", "", "s-1", "notes/a.txt")
		if err != nil {
			t.Fatalf("Stat: %v", err)
		}
		if info.Path != "notes/a.txt" || info.Size != 2 {
			t.Fatalf("stat = %+v, want path notes/a.txt size 2", info)
		}
		putStoreObject(t, ctx, ws, "agt", "", "s-1", "notes/a.txt", "v2")
		if got := readStoreObject(t, ctx, ws, "agt", "", "s-1", "notes/a.txt"); got != "v2" {
			t.Fatalf("overwrite get = %q, want v2", got)
		}
		assertStorePaths(t, ctx, ws, "agt", "", "s-1", []string{"notes/a.txt"})

		if err := ws.Delete(ctx, "agt", "", "s-1", "notes/a.txt"); err != nil {
			t.Fatalf("Delete: %v", err)
		}
		if _, err := ws.Get(ctx, "agt", "", "s-1", "notes/a.txt"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("Get after delete err = %v, want ErrNotFound", err)
		}
	})

	t.Run("project session fallback and explicit paths", func(t *testing.T) {
		ctx := context.Background()
		ws := newStore(t)
		putStoreObject(t, ctx, ws, "agt", "p-1", "", "shared.txt", "root")
		putStoreObject(t, ctx, ws, "agt", "p-1", "s-1", "local.txt", "session")
		putStoreObject(t, ctx, ws, "agt", "p-1", "s-1", "shared.txt", "session-wins")

		if got := readStoreObject(t, ctx, ws, "agt", "p-1", "s-1", "shared.txt"); got != "session-wins" {
			t.Fatalf("session override = %q, want session-wins", got)
		}
		if got := readStoreObject(t, ctx, ws, "agt", "p-1", "s-1", "local.txt"); got != "session" {
			t.Fatalf("session read = %q, want session", got)
		}
		if got := readStoreObject(t, ctx, ws, "agt", "p-1", "s-1", "missing.txt"); got != "" {
			t.Fatalf("unexpected missing read body %q", got)
		}
		if _, err := ws.Get(ctx, "agt", "p-1", "s-1", "missing.txt"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("missing get err = %v, want ErrNotFound", err)
		}
		if got := readStoreObject(t, ctx, ws, "agt", "p-1", "s-1", "s-1/local.txt"); got != "session" {
			t.Fatalf("explicit session path read = %q, want session", got)
		}
		assertStorePaths(t, ctx, ws, "agt", "p-1", "s-1", []string{"s-1/local.txt", "s-1/shared.txt", "shared.txt"})
	})

	t.Run("explicit project session accepts non prefixed session id", func(t *testing.T) {
		ctx := context.Background()
		ws := newStore(t)
		putStoreObject(t, ctx, ws, "agt", "p-1", "", "shared.txt", "root")
		putStoreObject(t, ctx, ws, "agt", "p-1", "chat-existing", "local.txt", "session")

		if got := readStoreObject(t, ctx, ws, "agt", "p-1", "chat-existing", "local.txt"); got != "session" {
			t.Fatalf("explicit non-prefixed session read = %q, want session", got)
		}
		if got := readStoreObject(t, ctx, ws, "agt", "p-1", "chat-existing", "chat-existing/local.txt"); got != "session" {
			t.Fatalf("explicit non-prefixed session path read = %q, want session", got)
		}
		assertStorePaths(t, ctx, ws, "agt", "p-1", "chat-existing", []string{"chat-existing/local.txt", "shared.txt"})
	})

	t.Run("agent tree aggregate path shape", func(t *testing.T) {
		ctx := context.Background()
		ws := newStore(t)
		putStoreObject(t, ctx, ws, "agt", "", "", "root.txt", "root")
		putStoreObject(t, ctx, ws, "agt", "", "s-1", "loose.txt", "session")
		putStoreObject(t, ctx, ws, "agt", "p-1", "", "shared.txt", "project")
		putStoreObject(t, ctx, ws, "agt", "p-1", "s-2", "chat.txt", "project-session")
		putStoreObject(t, ctx, ws, "agt", "p-1", "api-key-session", "api.txt", "api-session")

		assertStorePaths(t, ctx, ws, "agt", "", "", []string{
			"projects/p-1/api-key-session/api.txt",
			"projects/p-1/s-2/chat.txt",
			"projects/p-1/shared.txt",
			"root.txt",
			"sessions/s-1/loose.txt",
		})
		if got := readStoreObject(t, ctx, ws, "agt", "", "", "projects/p-1/api-key-session/api.txt"); got != "api-session" {
			t.Fatalf("agent-tree non-prefixed project session read = %q, want api-session", got)
		}
		info, err := ws.Stat(ctx, "agt", "", "", "projects/p-1/api-key-session/api.txt")
		if err != nil {
			t.Fatalf("agent-tree non-prefixed project session stat: %v", err)
		}
		if info.Path != "projects/p-1/api-key-session/api.txt" {
			t.Fatalf("agent-tree stat path = %q, want aggregate session path", info.Path)
		}
		if err := ws.Delete(ctx, "agt", "", "", "projects/p-1/api-key-session/api.txt"); err != nil {
			t.Fatalf("agent-tree non-prefixed project session delete: %v", err)
		}
		if _, err := ws.Get(ctx, "agt", "p-1", "api-key-session", "api.txt"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("deleted non-prefixed project session get err = %v, want ErrNotFound", err)
		}
	})

	t.Run("move conflict and missing source", func(t *testing.T) {
		ctx := context.Background()
		ws := newStore(t)
		if err := ws.Move(ctx, "agt", "", "missing", "p-1", "missing"); err != nil {
			t.Fatalf("Move missing source: %v", err)
		}
		putStoreObject(t, ctx, ws, "agt", "", "s-1", "a.txt", "loose")
		putStoreObject(t, ctx, ws, "agt", "p-1", "s-1", "b.txt", "dest")
		err := ws.Move(ctx, "agt", "", "s-1", "p-1", "s-1")
		if !errors.Is(err, ErrMoveDestinationExists) {
			t.Fatalf("Move conflict err = %v, want ErrMoveDestinationExists", err)
		}
		if got := readStoreObject(t, ctx, ws, "agt", "", "s-1", "a.txt"); got != "loose" {
			t.Fatalf("source after failed move = %q, want loose", got)
		}
		if err := ws.Delete(ctx, "agt", "p-1", "s-1", "b.txt"); err != nil {
			t.Fatalf("Delete destination: %v", err)
		}
		if err := ws.Move(ctx, "agt", "", "s-1", "p-1", "s-1"); err != nil {
			t.Fatalf("Move after empty destination: %v", err)
		}
		if got := readStoreObject(t, ctx, ws, "agt", "p-1", "s-1", "a.txt"); got != "loose" {
			t.Fatalf("moved file = %q, want loose", got)
		}
	})

	t.Run("skill paths round trip", func(t *testing.T) {
		ctx := context.Background()
		ws := newStore(t)
		putStoreObject(t, ctx, ws, "owner", "", "", "skill-bundles/demo/manifest.json", `{"name":"demo"}`)
		putStoreObject(t, ctx, ws, "owner", "", "", "skill-drafts/demo/files/SKILL.md", "# demo\n")

		assertStorePaths(t, ctx, ws, "owner", "", "", []string{
			"skill-bundles/demo/manifest.json",
			"skill-drafts/demo/files/SKILL.md",
		})
		if got := readStoreObject(t, ctx, ws, "owner", "", "", "skill-drafts/demo/files/SKILL.md"); got != "# demo\n" {
			t.Fatalf("skill draft body = %q", got)
		}
	})

	t.Run("rejects traversal and absolute paths", func(t *testing.T) {
		ctx := context.Background()
		ws := newStore(t)
		bad := []string{"../escape.txt", "/abs.txt", "safe/../escape.txt", "safe/../../escape.txt"}
		for _, p := range bad {
			if err := ws.Put(ctx, "agt", "", "", p, strings.NewReader("x"), 1, "text/plain"); err == nil {
				t.Fatalf("Put(%q) succeeded, want error", p)
			}
			if _, err := ws.Get(ctx, "agt", "", "", p); err == nil {
				t.Fatalf("Get(%q) succeeded, want error", p)
			}
			if _, err := ws.Stat(ctx, "agt", "", "", p); err == nil {
				t.Fatalf("Stat(%q) succeeded, want error", p)
			}
			if err := ws.Delete(ctx, "agt", "", "", p); err == nil {
				t.Fatalf("Delete(%q) succeeded, want error", p)
			}
		}
	})
}

func putStoreObject(t *testing.T, ctx context.Context, ws Store, agentID, projectID, sessionID, p, body string) {
	t.Helper()
	if err := ws.Put(ctx, agentID, projectID, sessionID, p, strings.NewReader(body), int64(len(body)), "text/plain"); err != nil {
		t.Fatalf("Put(%q): %v", p, err)
	}
}

func readStoreObject(t *testing.T, ctx context.Context, ws Store, agentID, projectID, sessionID, p string) string {
	t.Helper()
	rc, err := ws.Get(ctx, agentID, projectID, sessionID, p)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return ""
		}
		t.Fatalf("Get(%q): %v", p, err)
	}
	defer rc.Close()
	var buf bytes.Buffer
	if _, err := io.Copy(&buf, rc); err != nil {
		t.Fatalf("read %q: %v", p, err)
	}
	return buf.String()
}

func assertStorePaths(t *testing.T, ctx context.Context, ws Store, agentID, projectID, sessionID string, want []string) {
	t.Helper()
	files, err := ws.List(ctx, agentID, projectID, sessionID)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	got := make([]string, 0, len(files))
	for _, file := range files {
		got = append(got, file.Path)
	}
	sort.Strings(got)
	sort.Strings(want)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("paths = %#v, want %#v", got, want)
	}
}
