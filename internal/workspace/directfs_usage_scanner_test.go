package workspace

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/store"
)

func TestDirectFSUsageScannerCountsDurableSessionFiles(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink behavior differs on windows")
	}
	ctx := context.Background()
	root := t.TempDir()
	db := openRuntimeTestDB(t, root)
	direct, err := NewDirectFSStore(filepath.Join(root, "directfs"))
	if err != nil {
		t.Fatalf("NewDirectFSStore: %v", err)
	}
	if err := db.SaveSession(ctx, "u-1", "agt", "s-usage", &store.SessionRecord{}); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	if err := direct.Put(ctx, "agt", "", "s-usage", "notes/a.txt", strings.NewReader("hello"), 5, "text/plain"); err != nil {
		t.Fatalf("Put durable: %v", err)
	}
	scopeRoot, ok := direct.SessionScopeDir("agt", "", "s-usage")
	if !ok {
		t.Fatal("SessionScopeDir unavailable")
	}
	if err := os.MkdirAll(filepath.Join(scopeRoot, "node_modules/pkg"), 0o755); err != nil {
		t.Fatalf("mkdir runtime: %v", err)
	}
	if err := os.WriteFile(filepath.Join(scopeRoot, "node_modules/pkg/big.js"), []byte("ignored"), 0o644); err != nil {
		t.Fatalf("write runtime: %v", err)
	}
	outside := filepath.Join(root, "outside")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatalf("mkdir outside: %v", err)
	}
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("ignored"), 0o644); err != nil {
		t.Fatalf("write outside: %v", err)
	}
	if err := os.Symlink(outside, filepath.Join(scopeRoot, "link")); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	scanner, err := NewDirectFSUsageScanner(DirectFSUsageScannerOptions{Store: db, Scoper: direct})
	if err != nil {
		t.Fatalf("NewDirectFSUsageScanner: %v", err)
	}
	res, err := scanner.ScanBatch(ctx, DirectFSUsageScanOptions{StaleBefore: time.Now().UTC(), Limit: 10})
	if err != nil {
		t.Fatalf("ScanBatch: %v", err)
	}
	if res.Scanned != 1 || res.Failed != 0 || res.TotalHotBytes != 5 {
		t.Fatalf("scan result = %+v, want one durable 5-byte file", res)
	}
	rows, err := db.ListWorkspaceFSSessionUsage(ctx, store.WorkspaceFSSessionUsageQuery{UserID: "u-1", Limit: 10})
	if err != nil {
		t.Fatalf("ListWorkspaceFSSessionUsage: %v", err)
	}
	if len(rows) != 1 || rows[0].State != store.WorkspaceFSUsageHot || rows[0].HotSizeBytes != 5 || rows[0].FileCount != 1 {
		t.Fatalf("usage row = %+v", rows)
	}
}

func TestDirectFSUsageScannerMarksMissingSessionNotPresent(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	db := openRuntimeTestDB(t, root)
	direct, err := NewDirectFSStore(filepath.Join(root, "directfs"))
	if err != nil {
		t.Fatalf("NewDirectFSStore: %v", err)
	}
	if err := db.SaveSession(ctx, "u-1", "agt", "missing-session", &store.SessionRecord{}); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	scanner, err := NewDirectFSUsageScanner(DirectFSUsageScannerOptions{Store: db, Scoper: direct})
	if err != nil {
		t.Fatalf("NewDirectFSUsageScanner: %v", err)
	}
	if _, err := scanner.ScanBatch(ctx, DirectFSUsageScanOptions{StaleBefore: time.Now().UTC(), Limit: 10}); err != nil {
		t.Fatalf("ScanBatch: %v", err)
	}
	rows, err := db.ListWorkspaceFSSessionUsage(ctx, store.WorkspaceFSSessionUsageQuery{UserID: "u-1", Limit: 10})
	if err != nil {
		t.Fatalf("ListWorkspaceFSSessionUsage: %v", err)
	}
	if len(rows) != 1 || rows[0].State != store.WorkspaceFSUsageNotPresent || rows[0].HotSizeBytes != 0 {
		t.Fatalf("missing usage row = %+v", rows)
	}
}
