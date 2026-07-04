package setup

import (
	"context"
	"errors"
	"io"
	"path"
	"strings"

	"github.com/fastclaw-ai/fastclaw/internal/store"
	"github.com/fastclaw-ai/fastclaw/internal/workspace"
)

type workspaceFileItem struct {
	ID          string
	Path        string
	LogicalPath string
	DisplayName string
	ScopeKind   string
	// WorkspaceSection is the mode-aware display bucket the frontend
	// groups by, so it never has to reverse-engineer "shared vs. this
	// session" from the raw path (which used to surface a bare
	// sessionID folder). Derived from ScopeKind + the project's mode.
	WorkspaceSection string
	Size             int64
	ContentType      string
	ModTime          int64
}

// Display buckets returned to the frontend. See workspaceFileItem.WorkspaceSection.
const (
	workspaceSectionProjectShared    = "project_shared"
	workspaceSectionSessionPrivate   = "session_private"
	workspaceSectionProjectWorkspace = "project_workspace"
)

// workspaceSectionForScope maps a file's storage scope + the project's
// workspace mode to the display bucket the UI groups by.
//
//   - shared project: every file is one flat "Project workspace".
//   - isolated project: project-root files are "Project shared", each
//     session's private files are "This session" (session_private).
//   - loose session (no project): session_private.
//   - agent-root aggregate view: no section (empty) — the aggregate tree
//     spans scopes and isn't grouped.
func workspaceSectionForScope(scopeKind, mode string) string {
	if mode == store.ProjectWorkspaceModeShared {
		switch scopeKind {
		case string(workspace.ScopeKindProjectRoot), string(workspace.ScopeKindProjectSession):
			return workspaceSectionProjectWorkspace
		}
	}
	switch scopeKind {
	case string(workspace.ScopeKindProjectRoot):
		return workspaceSectionProjectShared
	case string(workspace.ScopeKindProjectSession), string(workspace.ScopeKindSession):
		return workspaceSectionSessionPrivate
	default:
		return ""
	}
}

func (s *Server) listWorkspaceFiles(ctx context.Context, userID string, view workspace.ViewRef) (int64, []workspaceFileItem, error) {
	if s.workspace == nil || s.workspace.Store == nil {
		return 0, nil, errors.New("no workspace")
	}
	if err := s.restoreArchivedWorkspaceView(ctx, userID, view); err != nil {
		return 0, nil, err
	}
	files, err := s.workspace.Store.List(ctx, view.AgentID, view.ProjectID, view.SessionID)
	if err != nil {
		return 0, nil, err
	}
	revision, _ := s.currentWorkspaceRevision(ctx, view)
	modeFor := s.workspaceModeResolver(ctx, userID, view)
	out := make([]workspaceFileItem, 0, len(files))
	for _, file := range files {
		item := workspaceFileItemFromObject(view, file, modeFor(file.Path))
		if item.Path == "" {
			continue
		}
		out = append(out, item)
	}
	return revision, out, nil
}

// workspaceModeResolver returns a per-file mode lookup. For a single-project
// view the mode is fixed; for the agent-tree aggregate (which spans projects)
// the mode is resolved from each file's projects/<pid>/ prefix and cached, so
// a shared project's files never get split onto a phantom session subdir while
// an isolated project's still do.
func (s *Server) workspaceModeResolver(ctx context.Context, userID string, view workspace.ViewRef) func(path string) string {
	if view.Kind != workspace.ViewKindAgentTree {
		mode := s.projectWorkspaceModeForView(ctx, userID, view)
		return func(string) string { return mode }
	}
	cache := map[string]string{}
	return func(p string) string {
		rest, ok := strings.CutPrefix(strings.Trim(strings.TrimSpace(p), "/"), "projects/")
		if !ok {
			return ""
		}
		projectID, _, hasProjectPath := strings.Cut(rest, "/")
		if !hasProjectPath || projectID == "" {
			return ""
		}
		if mode, seen := cache[projectID]; seen {
			return mode
		}
		mode := s.projectWorkspaceMode(ctx, userID, view.AgentID, projectID)
		cache[projectID] = mode
		return mode
	}
}

// projectWorkspaceModeForView resolves the workspace mode for a view.
// Returns "" for non-project views (loose session / agent aggregate),
// where no mode-aware sectioning applies. A project whose row can't be
// read falls back to the default so files still get a sensible section.
func (s *Server) projectWorkspaceModeForView(ctx context.Context, userID string, view workspace.ViewRef) string {
	return s.projectWorkspaceMode(ctx, userID, view.AgentID, view.ProjectID)
}

// projectWorkspaceMode resolves a project's workspace mode by id.
// Returns "" when there's no project (loose session / agent aggregate).
// A project whose row can't be read falls back to the default so
// callers still get sensible mode-aware behavior.
func (s *Server) projectWorkspaceMode(ctx context.Context, userID, agentID, projectID string) string {
	if projectID == "" || s.dataStore == nil {
		return ""
	}
	p, err := s.dataStore.GetProject(ctx, userID, agentID, projectID)
	if err != nil || p == nil || p.WorkspaceMode == "" {
		return store.ProjectWorkspaceModeIsolatedSessions
	}
	return p.WorkspaceMode
}

func (s *Server) currentWorkspaceRevision(ctx context.Context, view workspace.ViewRef) (int64, bool) {
	if s.workspace == nil || s.workspace.Backend == nil {
		return 0, false
	}
	rev, err := s.workspace.Backend.CurrentViewRevision(ctx, view.AgentID, view.ProjectID, view.SessionID)
	if err != nil {
		return 0, false
	}
	return rev.Revision, true
}

func workspaceFileItemFromObject(view workspace.ViewRef, file workspace.ObjectInfo, mode string) workspaceFileItem {
	filePath := file.Path
	logicalPath := logicalPathForWorkspaceObject(view, filePath, mode)
	scopeKind := scopeKindForWorkspaceObject(view, filePath, mode)
	return workspaceFileItem{
		ID:               filePath,
		Path:             filePath,
		LogicalPath:      logicalPath,
		DisplayName:      path.Base(logicalPath),
		ScopeKind:        scopeKind,
		WorkspaceSection: workspaceSectionForScope(scopeKind, mode),
		Size:             file.Size,
		ContentType:      file.ContentType,
		ModTime:          file.ModTime.Unix(),
	}
}

func workspaceFileItemResponse(file workspaceFileItem) map[string]any {
	return map[string]any{
		"id":               file.ID,
		"path":             file.Path,
		"logicalPath":      file.LogicalPath,
		"displayName":      file.DisplayName,
		"scopeKind":        file.ScopeKind,
		"workspaceSection": file.WorkspaceSection,
		"size":             file.Size,
		"contentType":      file.ContentType,
		"modTime":          file.ModTime,
		"updatedAt":        file.ModTime,
	}
}

func logicalPathForWorkspaceObject(view workspace.ViewRef, p, mode string) string {
	p = strings.Trim(strings.TrimSpace(path.Clean("/"+p)), "/")
	if view.Kind == workspace.ViewKindAgentTree {
		if rest, ok := strings.CutPrefix(p, "sessions/"); ok {
			_, logicalPath, hasPath := strings.Cut(rest, "/")
			if hasPath {
				return logicalPath
			}
			return ""
		}
		if rest, ok := strings.CutPrefix(p, "projects/"); ok {
			_, afterProject, hasProjectPath := strings.Cut(rest, "/")
			if !hasProjectPath {
				return ""
			}
			// A shared project has no session subspace, so its files stay
			// flat under the project root even if the first segment happens
			// to look like an s-* session key.
			if mode == store.ProjectWorkspaceModeShared {
				return afterProject
			}
			if sid, logicalPath, hasSessionPath := strings.Cut(afterProject, "/"); hasSessionPath && workspace.IsSessionPathSegment(sid) {
				return logicalPath
			}
			return afterProject
		}
	}
	if view.Kind == workspace.ViewKindProjectTree && view.SessionID == "" {
		// Shared project: never peel off an s-* prefix as a session dir.
		if mode == store.ProjectWorkspaceModeShared {
			return p
		}
		if sid, logicalPath, hasSessionPath := strings.Cut(p, "/"); hasSessionPath && workspace.IsSessionPathSegment(sid) {
			return logicalPath
		}
	}
	if view.Kind == workspace.ViewKindProjectTree && view.SessionID != "" {
		if rest, ok := strings.CutPrefix(p, view.SessionID+"/"); ok {
			return rest
		}
	}
	return p
}

func scopeKindForWorkspaceObject(view workspace.ViewRef, p, mode string) string {
	switch view.Kind {
	case workspace.ViewKindSession:
		return string(workspace.ScopeKindSession)
	case workspace.ViewKindProjectTree:
		if view.SessionID != "" {
			if strings.HasPrefix(p, view.SessionID+"/") {
				return string(workspace.ScopeKindProjectSession)
			}
			return string(workspace.ScopeKindProjectRoot)
		}
		// Shared project: every file lives at the project root.
		if mode == store.ProjectWorkspaceModeShared {
			return string(workspace.ScopeKindProjectRoot)
		}
		if first, _, ok := strings.Cut(p, "/"); ok && workspace.IsSessionPathSegment(first) {
			return string(workspace.ScopeKindProjectSession)
		}
		return string(workspace.ScopeKindProjectRoot)
	default:
		if strings.HasPrefix(p, "sessions/") {
			return string(workspace.ScopeKindSession)
		}
		if rest, ok := strings.CutPrefix(p, "projects/"); ok {
			_, afterProject, hasProjectPath := strings.Cut(rest, "/")
			if !hasProjectPath {
				return string(workspace.ScopeKindProjectRoot)
			}
			// Shared project: no session subspace, so every file is
			// project-root even if a directory is named like a session key.
			if mode == store.ProjectWorkspaceModeShared {
				return string(workspace.ScopeKindProjectRoot)
			}
			if sid, _, hasSessionPath := strings.Cut(afterProject, "/"); hasSessionPath && workspace.IsSessionPathSegment(sid) {
				return string(workspace.ScopeKindProjectSession)
			}
			return string(workspace.ScopeKindProjectRoot)
		}
		return string(workspace.ScopeKindAgentRoot)
	}
}

func (s *Server) openWorkspaceFile(ctx context.Context, userID string, view workspace.ViewRef, p string) (io.ReadCloser, string, error) {
	if s.workspace == nil || s.workspace.Store == nil {
		return nil, "", errors.New("no workspace")
	}
	if err := s.restoreArchivedWorkspaceView(ctx, userID, view); err != nil {
		return nil, "", err
	}
	rc, err := s.workspace.Store.Get(ctx, view.AgentID, view.ProjectID, view.SessionID, p)
	if err != nil {
		return nil, "", err
	}
	mode := s.workspaceModeResolver(ctx, userID, view)(p)
	return rc, path.Base(logicalPathForWorkspaceObject(view, p, mode)), nil
}

func (s *Server) restoreArchivedWorkspaceView(ctx context.Context, userID string, view workspace.ViewRef) error {
	if s.workspace == nil || s.workspace.Archive == nil || view.SessionID == "" {
		return nil
	}
	return s.workspace.Archive.RestoreOnAccess(ctx, userID, view.AgentID, view.ProjectID, view.SessionID)
}

func (s *Server) openUniqueAgentTreeLogicalFile(ctx context.Context, userID string, view workspace.ViewRef, p string) (io.ReadCloser, string, error) {
	if s.workspace == nil || s.workspace.Store == nil || view.Kind != workspace.ViewKindAgentTree {
		return nil, "", workspace.ErrNotFound
	}
	logicalPath := strings.Trim(strings.TrimSpace(path.Clean("/"+p)), "/")
	if logicalPath == "" || strings.Contains(logicalPath, "/") {
		return nil, "", workspace.ErrNotFound
	}
	files, err := s.workspace.Store.List(ctx, view.AgentID, "", "")
	if err != nil {
		return nil, "", err
	}
	modeFor := s.workspaceModeResolver(ctx, userID, view)
	var match string
	for _, file := range files {
		if logicalPathForWorkspaceObject(view, file.Path, modeFor(file.Path)) != logicalPath {
			continue
		}
		if match != "" && match != file.Path {
			return nil, "", workspace.ErrNotFound
		}
		match = file.Path
	}
	if match == "" {
		return nil, "", workspace.ErrNotFound
	}
	return s.openWorkspaceFile(ctx, userID, view, match)
}
