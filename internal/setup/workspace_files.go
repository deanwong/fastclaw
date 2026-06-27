package setup

import (
	"context"
	"errors"
	"io"
	"path"
	"strings"

	"github.com/fastclaw-ai/fastclaw/internal/workspace"
)

type workspaceFileItem struct {
	ID          string
	Path        string
	LogicalPath string
	DisplayName string
	ScopeKind   string
	Size        int64
	ContentType string
	ModTime     int64
}

func (s *Server) catalogWorkspaceFiles() *workspace.FileService {
	if s == nil || s.workspace == nil {
		return nil
	}
	return s.workspace.Files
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
	out := make([]workspaceFileItem, 0, len(files))
	for _, file := range files {
		item := workspaceFileItemFromObject(view, file)
		s.refineCatalogWorkspaceFileItem(ctx, view, &item)
		if item.Path == "" {
			continue
		}
		s.fillCatalogWorkspaceFileID(ctx, view, &item)
		out = append(out, item)
	}
	return revision, out, nil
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

func (s *Server) refineCatalogWorkspaceFileItem(ctx context.Context, view workspace.ViewRef, item *workspaceFileItem) {
	if s.catalogWorkspaceFiles() == nil || item == nil {
		return
	}
	file, err := s.resolveCatalogWorkspaceFile(ctx, view, item.Path)
	if err != nil || file == nil {
		return
	}
	item.LogicalPath = file.LogicalPath
	item.DisplayName = file.DisplayName
	item.ScopeKind = string(file.ScopeKind)
}

func workspaceFileItemFromObject(view workspace.ViewRef, file workspace.ObjectInfo) workspaceFileItem {
	filePath := file.Path
	logicalPath := logicalPathForWorkspaceObject(view, filePath)
	return workspaceFileItem{
		ID:          filePath,
		Path:        filePath,
		LogicalPath: logicalPath,
		DisplayName: path.Base(logicalPath),
		ScopeKind:   scopeKindForWorkspaceObject(view, filePath),
		Size:        file.Size,
		ContentType: file.ContentType,
		ModTime:     file.ModTime.Unix(),
	}
}

func workspaceFileItemResponse(file workspaceFileItem) map[string]any {
	return map[string]any{
		"id":          file.ID,
		"path":        file.Path,
		"logicalPath": file.LogicalPath,
		"displayName": file.DisplayName,
		"scopeKind":   file.ScopeKind,
		"size":        file.Size,
		"contentType": file.ContentType,
		"modTime":     file.ModTime,
		"updatedAt":   file.ModTime,
	}
}

func (s *Server) fillCatalogWorkspaceFileID(ctx context.Context, view workspace.ViewRef, item *workspaceFileItem) {
	if s.catalogWorkspaceFiles() == nil || item == nil {
		return
	}
	file, err := s.resolveCatalogWorkspaceFile(ctx, view, item.Path)
	if err == nil && file != nil {
		item.ID = file.ID
	}
}

func (s *Server) resolveCatalogWorkspaceFile(ctx context.Context, view workspace.ViewRef, p string) (*workspace.FileRecord, error) {
	files := s.catalogWorkspaceFiles()
	if files == nil {
		return nil, workspace.ErrNotFound
	}
	var firstErr error = workspace.ErrNotFound
	for _, target := range workspaceFileResolveTargets(view, p) {
		file, err := files.ResolveByLogicalPath(ctx, target.view, target.logicalPath)
		if err == nil {
			return file, nil
		}
		if firstErr == nil || errors.Is(firstErr, workspace.ErrNotFound) {
			firstErr = err
		}
		if !errors.Is(err, workspace.ErrNotFound) {
			return nil, err
		}
	}
	return nil, firstErr
}

type workspaceFileResolveCandidate struct {
	view        workspace.ViewRef
	logicalPath string
}

func workspaceFileResolveTargets(view workspace.ViewRef, p string) []workspaceFileResolveCandidate {
	resolveView, logicalPath := view, p
	if view.Kind == workspace.ViewKindAgentTree {
		projectID, sessionID, path := workspaceScopeFromAggregatePath(p)
		logicalPath = path
		switch {
		case projectID != "":
			resolveView = workspace.ViewRef{
				Kind:      workspace.ViewKindProjectTree,
				AgentID:   view.AgentID,
				ProjectID: projectID,
				SessionID: sessionID,
			}
		case sessionID != "":
			resolveView = workspace.ViewRef{Kind: workspace.ViewKindSession, AgentID: view.AgentID, SessionID: sessionID}
		default:
			resolveView = workspace.ViewRef{Kind: workspace.ViewKindAgentTree, AgentID: view.AgentID}
		}
	}
	out := []workspaceFileResolveCandidate{{view: resolveView, logicalPath: logicalPath}}
	if view.Kind == workspace.ViewKindAgentTree {
		if rest, ok := strings.CutPrefix(strings.Trim(strings.TrimSpace(p), "/"), "projects/"); ok {
			if projectID, afterProject, hasProjectPath := strings.Cut(rest, "/"); hasProjectPath {
				if sessionID, path, hasSessionPath := strings.Cut(afterProject, "/"); hasSessionPath {
					candidate := workspaceFileResolveCandidate{
						view:        workspace.ViewRef{Kind: workspace.ViewKindProjectTree, AgentID: view.AgentID, ProjectID: projectID, SessionID: sessionID},
						logicalPath: path,
					}
					if candidate != out[0] {
						out = append([]workspaceFileResolveCandidate{candidate}, out...)
					}
				}
			}
		}
	}
	return out
}

func logicalPathForWorkspaceObject(view workspace.ViewRef, p string) string {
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
			if sid, logicalPath, hasSessionPath := strings.Cut(afterProject, "/"); hasSessionPath && workspace.IsSessionPathSegment(sid) {
				return logicalPath
			}
			return afterProject
		}
	}
	if view.Kind == workspace.ViewKindProjectTree && view.SessionID == "" {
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

func scopeKindForWorkspaceObject(view workspace.ViewRef, p string) string {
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
	return rc, path.Base(logicalPathForWorkspaceObject(view, p)), nil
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
	var match string
	for _, file := range files {
		if logicalPathForWorkspaceObject(view, file.Path) != logicalPath {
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
