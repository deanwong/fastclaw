package tools

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/fastclaw-ai/fastclaw/internal/logx"
	"github.com/fastclaw-ai/fastclaw/internal/workspace"
)

// syncWorkingDirToWorkspaceStore upserts files from the current materialized
// working directory back into the catalog-backed workspace store. The local
// tree is only a cache, so absence on disk must not delete catalog files: a
// stale or empty materialized directory is not evidence that the user deleted
// durable workspace content.
func (r *Registry) syncWorkingDirToWorkspaceStore(ctx context.Context, workDir, projectID, sessionID string) {
	if r == nil || r.workspaceStore == nil || r.agentID == "" || workDir == "" {
		return
	}
	walkErr := filepath.WalkDir(workDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(workDir, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if workspace.IsMaterializedInternalFile(rel) {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return r.workspaceStore.Put(ctx, r.agentID, projectID, sessionID, rel, strings.NewReader(string(data)), int64(len(data)), "")
	})
	if walkErr != nil {
		logx.Warn(ctx, "workspace sync after host exec failed",
			"agent", r.agentID, "project", projectID, "session", sessionID, "dir", workDir, "error", walkErr)
		return
	}
}
