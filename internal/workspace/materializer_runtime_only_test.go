package workspace

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestMaterializerSkipsRuntimeOnlyCatalogPaths(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	blobStore := NewLocalBlobStore(filepath.Join(root, "blobs"))
	st := openTestCatalogStore(t, root)
	files := NewFileService(st, blobStore)
	view := ViewRef{Kind: ViewKindSession, AgentID: "agt", SessionID: "sess"}

	for path, data := range map[string][]byte{
		"src/app.py":                    []byte("print('ok')"),
		".venv/pyvenv.cfg":              []byte("home = /usr/bin"),
		"node_modules/pkg/index.js":     []byte("module.exports = {}"),
		".yarn/cache/pkg-npm-1.0.0.zip": []byte("zip"),
	} {
		if _, err := files.Upload(ctx, scopeForIDs("agt", "", "sess"), path, data, ""); err != nil {
			t.Fatal(err)
		}
	}

	mat := NewMaterializer(filepath.Join(root, "materialized"), files)
	dir, _, err := mat.Materialize(ctx, view)
	if err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "src", "app.py")); err != nil || !bytes.Equal(data, []byte("print('ok')")) {
		t.Fatalf("expected persisted source file, data=%q err=%v", data, err)
	}
	for _, path := range []string{".venv", "node_modules", ".yarn/cache"} {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(path))); !os.IsNotExist(err) {
			t.Fatalf("runtime-only path %q was materialized, stat err=%v", path, err)
		}
	}
}

func TestMaterializerSnapshotSkipsRuntimeOnlyPathsAndSymlinks(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "src", "app.py"), []byte("print('ok')"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, ".venv", "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".venv", "pyvenv.cfg"), []byte("home = /usr/bin"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/usr/bin/python", filepath.Join(root, "python-link")); err != nil {
		t.Fatal(err)
	}

	data, err := tarGzipDir(root)
	if err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	if err := untarGzipToDir(bytes.NewReader(data), out); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(out, "src", "app.py")); err != nil {
		t.Fatalf("expected source file in snapshot: %v", err)
	}
	for _, path := range []string{".venv", "python-link"} {
		if _, err := os.Lstat(filepath.Join(out, filepath.FromSlash(path))); !os.IsNotExist(err) {
			t.Fatalf("path %q should not be restored from snapshot, lstat err=%v", path, err)
		}
	}
}
