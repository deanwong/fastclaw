package sandbox

import (
	"context"

	workspace2 "github.com/fastclaw-ai/fastclaw/internal/workspace"
)

// projectModeCtxKey carries the owning project's workspace mode through
// ctx into the sandbox creation path. Threading it via context (instead
// of widening ExecutorPool.Get's signature) keeps the existing 4-tuple
// pool key untouched: shared-mode sessions still get their own container
// (no shared shell/process state), but the filesystem mount + workdir
// collapse onto the project root. Sites that don't know the mode (cron
// flushes, GC, admin reloads) call Get() unchanged and fall back to the
// isolated-sessions layout, which is the safe default.
type projectModeCtxKey struct{}

// WithProjectWorkspaceMode returns ctx tagged with the project's
// workspace mode. Empty mode is a no-op so callers don't have to
// nil-check before wrapping.
func WithProjectWorkspaceMode(ctx context.Context, mode string) context.Context {
	if mode == "" {
		return ctx
	}
	return context.WithValue(ctx, projectModeCtxKey{}, mode)
}

// ProjectWorkspaceModeFromContext extracts the mode set by
// WithProjectWorkspaceMode, or "" when no wrap happened.
func ProjectWorkspaceModeFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if v, ok := ctx.Value(projectModeCtxKey{}).(string); ok {
		return v
	}
	return ""
}

// poolViewRef resolves the mode-aware read/mount view for a sandbox
// scope. It routes through the one workspace resolver so the container's
// filesystem view matches the HTTP/API view exactly: in shared mode a
// project session collapses onto the project root (mount projects/<pid>/,
// workdir /workspace); in isolated mode it keeps the per-session subdir
// (mount projects/<pid>/, workdir /workspace/<sid>). The pool key stays
// per-session regardless — this only governs the mount, not the
// container identity.
func poolViewRef(ctx context.Context, agentID, projectID, sessionID string) workspace2.ViewRef {
	mode := ProjectWorkspaceModeFromContext(ctx)
	return workspace2.ResolveWorkspace(agentID, projectID, sessionID, mode).View
}
