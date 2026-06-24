package workspace

import (
	"path"
	"path/filepath"
	"strings"
)

func scopeForIDs(agentID, projectID, sessionID string) ScopeRef {
	switch {
	case projectID != "" && sessionID != "":
		return ScopeRef{Kind: ScopeKindProjectSession, AgentID: agentID, ProjectID: projectID, SessionID: sessionID}
	case projectID != "":
		return ScopeRef{Kind: ScopeKindProjectRoot, AgentID: agentID, ProjectID: projectID}
	case sessionID != "":
		return ScopeRef{Kind: ScopeKindSession, AgentID: agentID, SessionID: sessionID}
	default:
		return ScopeRef{Kind: ScopeKindAgentRoot, AgentID: agentID}
	}
}

func viewForIDs(agentID, projectID, sessionID string) ViewRef {
	switch {
	case projectID != "" && sessionID != "":
		return ViewRef{Kind: ViewKindProjectTree, AgentID: agentID, ProjectID: projectID, SessionID: sessionID}
	case projectID != "":
		return ViewRef{Kind: ViewKindProjectTree, AgentID: agentID, ProjectID: projectID}
	case sessionID != "":
		return ViewRef{Kind: ViewKindSession, AgentID: agentID, SessionID: sessionID}
	default:
		return ViewRef{Kind: ViewKindAgentTree, AgentID: agentID, ProjectID: projectID}
	}
}

func viewScopes(view ViewRef) []ScopeRef {
	switch view.Kind {
	case ViewKindProjectTree:
		scopes := []ScopeRef{
			{Kind: ScopeKindProjectRoot, AgentID: view.AgentID, ProjectID: view.ProjectID},
		}
		if view.SessionID != "" {
			scopes = append(scopes, ScopeRef{
				Kind:      ScopeKindProjectSession,
				AgentID:   view.AgentID,
				ProjectID: view.ProjectID,
				SessionID: view.SessionID,
			})
		}
		return scopes
	case ViewKindSession:
		return []ScopeRef{{Kind: ScopeKindSession, AgentID: view.AgentID, SessionID: view.SessionID}}
	default:
		return []ScopeRef{{Kind: ScopeKindAgentRoot, AgentID: view.AgentID}}
	}
}

func aggregateScopesFor(scope ScopeRef) []ScopeRef {
	out := []ScopeRef{{Kind: ScopeKindAgentTree, AgentID: scope.AgentID}}
	if scope.ProjectID != "" {
		out = append(out, ScopeRef{
			Kind:      ScopeKindProjectRoot,
			AgentID:   scope.AgentID,
			ProjectID: scope.ProjectID,
		})
		out = append(out, ScopeRef{
			Kind:      ScopeKindProjectTree,
			AgentID:   scope.AgentID,
			ProjectID: scope.ProjectID,
		})
	}
	return out
}

func normalizeLogicalPath(p string) string {
	clean := path.Clean("/" + strings.TrimSpace(p))
	return strings.TrimPrefix(clean, "/")
}

func displayNameForPath(p string) string {
	p = normalizeLogicalPath(p)
	if p == "" {
		return ""
	}
	return path.Base(p)
}

// IsSessionPathSegment reports whether a path segment follows the default web
// session namespace convention. Session keys may be arbitrary, so catalog-aware
// callers must not rely on this as the only way to identify project sessions.
func IsSessionPathSegment(segment string) bool {
	return strings.HasPrefix(segment, "s-")
}

func materializedPathForFile(file *FileRecord, view ViewRef) string {
	if file == nil {
		return ""
	}
	switch {
	case view.Kind == ViewKindAgentTree:
		switch file.ScopeKind {
		case ScopeKindProjectSession:
			return path.Join("projects", file.ProjectID, file.SessionID, file.LogicalPath)
		case ScopeKindProjectRoot:
			return path.Join("projects", file.ProjectID, file.LogicalPath)
		case ScopeKindSession:
			return path.Join("sessions", file.SessionID, file.LogicalPath)
		default:
			return file.LogicalPath
		}
	case view.Kind == ViewKindProjectTree && file.ScopeKind == ScopeKindProjectSession:
		return path.Join(file.SessionID, file.LogicalPath)
	default:
		return file.LogicalPath
	}
}

func logicalPathFromLegacyPath(projectID, sessionID, p string) string {
	p = filepath.ToSlash(strings.TrimPrefix(strings.TrimSpace(p), "/"))
	if projectID != "" && sessionID != "" {
		if strings.HasPrefix(p, sessionID+"/") {
			return strings.TrimPrefix(p, sessionID+"/")
		}
	}
	return p
}

func scopeAndLogicalPathFromStorePath(projectID, sessionID, p string) (string, string, string) {
	p = filepath.ToSlash(strings.Trim(strings.TrimSpace(p), "/"))
	if projectID != "" || sessionID != "" {
		return projectID, sessionID, logicalPathFromLegacyPath(projectID, sessionID, p)
	}
	if strings.HasPrefix(p, "sessions/") {
		rest := strings.TrimPrefix(p, "sessions/")
		if sid, logicalPath, ok := strings.Cut(rest, "/"); ok {
			return "", sid, logicalPath
		}
		return "", rest, ""
	}
	if strings.HasPrefix(p, "projects/") {
		rest := strings.TrimPrefix(p, "projects/")
		pid, afterProject, ok := strings.Cut(rest, "/")
		if !ok {
			return pid, "", ""
		}
		sid, logicalPath, hasSessionPath := strings.Cut(afterProject, "/")
		if hasSessionPath && IsSessionPathSegment(sid) {
			return pid, sid, logicalPath
		}
		return pid, "", afterProject
	}
	return "", "", p
}

func legacyPathForFile(file *FileRecord, view ViewRef) string {
	if file == nil {
		return ""
	}
	return materializedPathForFile(file, view)
}
