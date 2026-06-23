package sandbox

import "github.com/fastclaw-ai/fastclaw/internal/workspace"

// shouldSkipWorkspaceSnapshotPath reports whether a sandbox snapshot path is
// dependency/cache state that should not be mirrored into the durable workspace
// catalog. Build outputs such as dist/ and build/ are intentionally not skipped:
// they may be user-visible artifacts.
func shouldSkipWorkspaceSnapshotPath(p string) bool {
	return workspace.IsRuntimeOnlyPath(p)
}
