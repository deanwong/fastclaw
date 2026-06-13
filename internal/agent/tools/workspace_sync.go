package tools

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"log/slog"
)

func scopedStorePath(projectID, sessionID, rel string) string {
	rel = filepath.ToSlash(rel)
	if projectID != "" && sessionID != "" {
		return filepath.ToSlash(filepath.Join(sessionID, rel))
	}
	return rel
}

func scopeOwnsStorePath(projectID, sessionID, p string) bool {
	if projectID != "" && sessionID != "" {
		return strings.HasPrefix(filepath.ToSlash(p), sessionID+"/")
	}
	return true
}

// syncWorkingDirToWorkspaceStore mirrors the current materialized working
// directory back into the catalog-backed workspace store. This is the
// host-mode equivalent of the sandbox lifecycle sync: local disk remains
// just a cache/materialization layer, while the catalog+blob store stays
// authoritative for metadata and durable bytes.
func (r *Registry) syncWorkingDirToWorkspaceStore(ctx context.Context, workDir, projectID, sessionID string) {
	if r == nil || r.workspaceStore == nil || r.agentID == "" || workDir == "" {
		return
	}
	seen := map[string]struct{}{}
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
		seen[scopedStorePath(projectID, sessionID, rel)] = struct{}{}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return r.workspaceStore.Put(ctx, r.agentID, projectID, sessionID, rel, strings.NewReader(string(data)), int64(len(data)), "")
	})
	if walkErr != nil {
		slog.Warn("workspace sync after host exec failed",
			"agent", r.agentID, "project", projectID, "session", sessionID, "dir", workDir, "error", walkErr)
		return
	}

	storeFiles, err := r.workspaceStore.List(ctx, r.agentID, projectID, sessionID)
	if err != nil {
		slog.Warn("workspace sync list failed",
			"agent", r.agentID, "project", projectID, "session", sessionID, "dir", workDir, "error", err)
		return
	}
	for _, file := range storeFiles {
		if !scopeOwnsStorePath(projectID, sessionID, file.Path) {
			continue
		}
		if _, ok := seen[filepath.ToSlash(file.Path)]; ok {
			continue
		}
		if err := r.workspaceStore.Delete(ctx, r.agentID, projectID, sessionID, file.Path); err != nil {
			slog.Warn("workspace sync delete failed",
				"agent", r.agentID, "project", projectID, "session", sessionID, "path", file.Path, "error", err)
		}
	}
}
