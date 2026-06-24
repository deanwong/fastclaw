package workspace

import (
	"errors"
	"mime"
	"os"
	"path"
	"path/filepath"
	"sort"
)

func (s *DirectFSStore) ownerRoot(agentID string) string {
	return filepath.Join(s.root, directFSAgentDir, directFSEncodeSegment(agentID))
}

func (s *DirectFSStore) scopeRoot(agentID, projectID, sessionID string) (string, error) {
	root := s.ownerRoot(agentID)
	switch {
	case projectID != "" && sessionID != "":
		return filepath.Join(root, directFSProjectsDir, directFSEncodeSegment(projectID), directFSEncodeSegment(sessionID)), nil
	case projectID != "":
		return filepath.Join(root, directFSProjectsDir, directFSEncodeSegment(projectID)), nil
	case sessionID != "":
		return filepath.Join(root, directFSSessionsDir, directFSEncodeSegment(sessionID)), nil
	default:
		return root, nil
	}
}

func (s *DirectFSStore) viewRoot(view ViewRef) (string, error) {
	switch view.Kind {
	case ViewKindProjectTree:
		return s.scopeRoot(view.AgentID, view.ProjectID, "")
	case ViewKindSession:
		return s.scopeRoot(view.AgentID, "", view.SessionID)
	default:
		return s.scopeRoot(view.AgentID, "", "")
	}
}

func (s *DirectFSStore) ensureProjectSessionDir(agentID, projectID, sessionID string) error {
	root, err := s.scopeRoot(agentID, projectID, sessionID)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(root, directFSSessionMarkerFile), []byte("ok\n"), 0o644)
}

func (s *DirectFSStore) isProjectSessionDir(agentID, projectID, encodedSegment string) bool {
	if _, ok := directFSDecodeSegment(encodedSegment); !ok {
		return false
	}
	marker := filepath.Join(s.ownerRoot(agentID), directFSProjectsDir, directFSEncodeSegment(projectID), encodedSegment, directFSSessionMarkerFile)
	info, err := os.Stat(marker)
	return err == nil && !info.IsDir()
}

func (s *DirectFSStore) walkFiles(root string, fn func(rel string, info os.FileInfo)) error {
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
			if rel != "." && (directFSIsInternalPath(rel) || IsRuntimeOnlyPath(rel)) {
				return filepath.SkipDir
			}
			return nil
		}
		if !info.Mode().IsRegular() || directFSIsInternalPath(rel) || IsRuntimeOnlyPath(rel) {
			return nil
		}
		fn(rel, info)
		return nil
	})
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func (s *DirectFSStore) pruneEmptyParents(scopeRoot string) {
	for dir := scopeRoot; dir != "" && directFSPathWithin(scopeRoot, dir); dir = filepath.Dir(dir) {
		_ = os.Remove(dir)
		if dir == scopeRoot {
			return
		}
	}
}

func directFSObjectInfo(p string, info os.FileInfo) *ObjectInfo {
	return &ObjectInfo{
		Path:        filepath.ToSlash(p),
		Size:        info.Size(),
		ContentType: mime.TypeByExtension(path.Ext(p)),
		ModTime:     info.ModTime().UTC(),
	}
}

func directFSMapFileErr(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return ErrNotFound
	}
	return err
}

func directFSDirHasUserFiles(dir string) (bool, error) {
	found := false
	err := filepath.Walk(dir, func(p string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			if os.IsNotExist(walkErr) {
				return filepath.SkipDir
			}
			return walkErr
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if info.IsDir() {
			return nil
		}
		if info.Mode().IsRegular() && !directFSIsInternalPath(rel) {
			found = true
			return filepath.SkipAll
		}
		return nil
	})
	if os.IsNotExist(err) {
		return false, nil
	}
	return found, err
}

func sortObjectInfos(infos []ObjectInfo) {
	sort.Slice(infos, func(i, j int) bool {
		return infos[i].Path < infos[j].Path
	})
}
