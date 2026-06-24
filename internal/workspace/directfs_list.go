package workspace

import (
	"os"
	"path"
	"path/filepath"
	"strings"
)

func (s *DirectFSStore) listAgentTree(agentID string) ([]ObjectInfo, error) {
	var out []ObjectInfo
	rootFiles, err := s.listAgentRootFiles(agentID)
	if err != nil {
		return nil, err
	}
	out = append(out, rootFiles...)
	if err := s.appendLooseSessions(agentID, &out); err != nil {
		return nil, err
	}
	if err := s.appendProjects(agentID, &out); err != nil {
		return nil, err
	}
	sortObjectInfos(out)
	return out, nil
}

func (s *DirectFSStore) appendLooseSessions(agentID string, out *[]ObjectInfo) error {
	entries, err := os.ReadDir(filepath.Join(s.ownerRoot(agentID), directFSSessionsDir))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, entry := range entries {
		sessionID, ok := directFSDecodeSegment(entry.Name())
		if !entry.IsDir() || !ok {
			continue
		}
		files, err := s.listScope(agentID, "", sessionID, path.Join("sessions", sessionID))
		if err != nil {
			return err
		}
		*out = append(*out, files...)
	}
	return nil
}

func (s *DirectFSStore) appendProjects(agentID string, out *[]ObjectInfo) error {
	entries, err := os.ReadDir(filepath.Join(s.ownerRoot(agentID), directFSProjectsDir))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, entry := range entries {
		projectID, ok := directFSDecodeSegment(entry.Name())
		if !entry.IsDir() || !ok {
			continue
		}
		files, err := s.listProjectTreeWithPrefix(agentID, projectID, path.Join("projects", projectID))
		if err != nil {
			return err
		}
		*out = append(*out, files...)
	}
	return nil
}

func (s *DirectFSStore) listAgentRootFiles(agentID string) ([]ObjectInfo, error) {
	root := s.ownerRoot(agentID)
	var out []ObjectInfo
	err := filepath.Walk(root, func(p string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			if os.IsNotExist(walkErr) {
				return filepath.SkipDir
			}
			return walkErr
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if info.IsDir() {
			if rel == directFSSessionsDir || rel == directFSProjectsDir {
				return filepath.SkipDir
			}
			if rel != "." && (directFSIsInternalPath(rel) || IsRuntimeOnlyPath(rel)) {
				return filepath.SkipDir
			}
			return nil
		}
		if !info.Mode().IsRegular() || directFSIsInternalPath(rel) || IsRuntimeOnlyPath(rel) {
			return nil
		}
		out = append(out, *directFSObjectInfo(rel, info))
		return nil
	})
	if os.IsNotExist(err) {
		return nil, nil
	}
	sortObjectInfos(out)
	return out, err
}

func (s *DirectFSStore) listProjectTree(agentID, projectID string) ([]ObjectInfo, error) {
	return s.listProjectTreeWithPrefix(agentID, projectID, "")
}

func (s *DirectFSStore) listProjectSessionTree(agentID, projectID, sessionID, prefix string) ([]ObjectInfo, error) {
	out, err := s.listProjectRoot(agentID, projectID, prefix)
	if err != nil {
		return nil, err
	}
	files, err := s.listScope(agentID, projectID, sessionID, path.Join(prefix, sessionID))
	if err != nil {
		return nil, err
	}
	out = append(out, files...)
	sortObjectInfos(out)
	return out, nil
}

func (s *DirectFSStore) listProjectRoot(agentID, projectID, prefix string) ([]ObjectInfo, error) {
	projectRoot, err := s.scopeRoot(agentID, projectID, "")
	if err != nil {
		return nil, err
	}
	var out []ObjectInfo
	if err := s.walkFiles(projectRoot, func(rel string, info os.FileInfo) {
		first, _, _ := strings.Cut(rel, "/")
		if s.isProjectSessionDir(agentID, projectID, first) {
			return
		}
		out = append(out, *directFSObjectInfo(path.Join(prefix, rel), info))
	}); err != nil {
		return nil, err
	}
	sortObjectInfos(out)
	return out, nil
}

func (s *DirectFSStore) listProjectTreeWithPrefix(agentID, projectID, prefix string) ([]ObjectInfo, error) {
	out, err := s.listProjectRoot(agentID, projectID, prefix)
	if err != nil {
		return nil, err
	}
	projectRoot, err := s.scopeRoot(agentID, projectID, "")
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(projectRoot)
	if err != nil {
		if os.IsNotExist(err) {
			return out, nil
		}
		return nil, err
	}
	for _, entry := range entries {
		if !entry.IsDir() || !s.isProjectSessionDir(agentID, projectID, entry.Name()) {
			continue
		}
		sessionID, ok := directFSDecodeSegment(entry.Name())
		if !ok {
			continue
		}
		files, err := s.listScope(agentID, projectID, sessionID, path.Join(prefix, sessionID))
		if err != nil {
			return nil, err
		}
		out = append(out, files...)
	}
	sortObjectInfos(out)
	return out, nil
}

func (s *DirectFSStore) listScope(agentID, projectID, sessionID, prefix string) ([]ObjectInfo, error) {
	scopeRoot, err := s.scopeRoot(agentID, projectID, sessionID)
	if err != nil {
		return nil, err
	}
	var out []ObjectInfo
	if err := s.walkFiles(scopeRoot, func(rel string, info os.FileInfo) {
		out = append(out, *directFSObjectInfo(path.Join(prefix, rel), info))
	}); err != nil {
		return nil, err
	}
	sortObjectInfos(out)
	return out, nil
}
