package gateway

import (
	"path/filepath"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/config"
)

func TestEffectiveWorkspaceStoreRoot(t *testing.T) {
	workspaceRoot := "/tmp/fastclaw"
	if got := effectiveWorkspaceStoreRoot(config.WorkspaceStoreCfg{}, workspaceRoot); got != filepath.Join(workspaceRoot, "workspace-store") {
		t.Fatalf("default workspace store root = %q", got)
	}
	if got := effectiveWorkspaceStoreRoot(config.WorkspaceStoreCfg{Root: "/mnt/directfs/root"}, workspaceRoot); got != "/mnt/directfs/root" {
		t.Fatalf("configured workspace store root = %q", got)
	}
}
