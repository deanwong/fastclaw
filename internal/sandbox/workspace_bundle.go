package sandbox

import (
	"context"
	"os"
	"path/filepath"

	"github.com/fastclaw-ai/fastclaw/internal/workspace"
)

type localDirBundler interface {
	addLocalDir(localRoot, sandboxPrefix string) (int, error)
}

func addMaterializedWorkspaceToBundle(ctx context.Context, b localDirBundler, ws workspace.Store, agentID, projectID, sessionID string) (int, error) {
	if ws == nil {
		return 0, nil
	}
	ms, ok := ws.(workspace.MaterializedStore)
	if !ok {
		return 0, workspace.ErrNotFound
	}
	root, _, err := ms.MaterializeScope(ctx, agentID, projectID, sessionID)
	if err != nil {
		return 0, err
	}
	if projectID != "" && sessionID != "" {
		if err := os.MkdirAll(filepath.Join(root, sessionID), 0o755); err != nil {
			return 0, err
		}
	}
	return b.addLocalDir(root, "workspace")
}
