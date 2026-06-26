package workspace

import (
	"os"
	"path"
	"strings"
)

type directFSResolvedPath struct {
	path        string
	scopeRoot   string
	displayPath string
}

func (s *DirectFSStore) resolveRead(agentID, projectID, sessionID, p string) (directFSResolvedPath, error) {
	if err := validateStorePath(p); err != nil {
		return directFSResolvedPath{}, err
	}
	if projectID == "" && sessionID == "" {
		return s.resolveAgentTreePath(agentID, p)
	}
	projectID, sessionID, logicalPath := scopeAndLogicalPathFromStorePath(projectID, sessionID, p)
	if projectID != "" && sessionID != "" {
		prefix := sessionID + "/"
		if strings.HasPrefix(logicalPath, prefix) {
			logicalPath = strings.TrimPrefix(logicalPath, prefix)
		}
		if resolved, ok, err := s.tryResolveFile(agentID, projectID, sessionID, logicalPath, path.Join(sessionID, logicalPath)); err != nil || ok {
			return resolved, err
		}
		if resolved, ok, err := s.tryResolveFile(agentID, projectID, "", logicalPath, logicalPath); err != nil || ok {
			return resolved, err
		}
		return directFSResolvedPath{}, ErrNotFound
	}
	if resolved, ok, err := s.tryResolveFile(agentID, projectID, sessionID, logicalPath, logicalPath); err != nil || ok {
		return resolved, err
	}
	return directFSResolvedPath{}, ErrNotFound
}

func (s *DirectFSStore) resolveAgentTreePath(agentID, p string) (directFSResolvedPath, error) {
	for _, candidate := range agentTreePathCandidates(p) {
		displayPath := candidate.logicalPath
		if candidate.projectID != "" && candidate.sessionID != "" {
			displayPath = path.Join("projects", candidate.projectID, candidate.sessionID, candidate.logicalPath)
		} else if candidate.projectID != "" {
			displayPath = path.Join("projects", candidate.projectID, candidate.logicalPath)
		} else if candidate.sessionID != "" {
			displayPath = path.Join("sessions", candidate.sessionID, candidate.logicalPath)
		}
		resolved, ok, err := s.tryResolveFile(agentID, candidate.projectID, candidate.sessionID, candidate.logicalPath, displayPath)
		if err != nil || ok {
			return resolved, err
		}
	}
	return directFSResolvedPath{}, ErrNotFound
}

func (s *DirectFSStore) tryResolveFile(agentID, projectID, sessionID, logicalPath, displayPath string) (directFSResolvedPath, bool, error) {
	scopeRoot, err := s.scopeRoot(agentID, projectID, sessionID)
	if err != nil {
		return directFSResolvedPath{}, false, err
	}
	if _, err := os.Stat(scopeRoot); err != nil {
		if os.IsNotExist(err) {
			return directFSResolvedPath{}, false, nil
		}
		return directFSResolvedPath{}, false, err
	}
	target, err := directFSResolveUserPath(scopeRoot, logicalPath)
	if err != nil {
		return directFSResolvedPath{}, false, err
	}
	info, err := os.Stat(target)
	if err != nil {
		if os.IsNotExist(err) {
			return directFSResolvedPath{}, false, nil
		}
		return directFSResolvedPath{}, false, err
	}
	if info.IsDir() {
		return directFSResolvedPath{}, false, nil
	}
	return directFSResolvedPath{path: target, scopeRoot: scopeRoot, displayPath: displayPath}, true, nil
}
