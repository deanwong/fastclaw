package sandbox

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestDockerSnapshotSkipsRuntimeOnlyPathsAndSymlinks(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "keep.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, ".venv", "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".venv", "bin", "activate"), []byte("activate"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/usr/bin/python", filepath.Join(root, "python-link")); err != nil {
		t.Fatal(err)
	}

	ex := &DockerExecutor{sb: &DockerSandbox{workspace: root}}
	files, err := ex.SnapshotWorkspace(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if string(files["keep.txt"]) != "keep" {
		t.Fatalf("expected keep.txt in snapshot, got %q", files["keep.txt"])
	}
	for _, path := range []string{".venv/bin/activate", "python-link"} {
		if _, ok := files[path]; ok {
			t.Fatalf("path %q should not be in Docker snapshot", path)
		}
	}
}
