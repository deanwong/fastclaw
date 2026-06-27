package workspace

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"time"
)

type DirectFSStore struct {
	root string
}

func NewDirectFSStore(root string) (*DirectFSStore, error) {
	cleanRoot, err := directFSNormalizeRoot(root)
	if err != nil {
		return nil, err
	}
	if err := directFSValidateRoot(cleanRoot); err != nil {
		return nil, err
	}
	return &DirectFSStore{root: cleanRoot}, nil
}

func (s *DirectFSStore) Put(ctx context.Context, agentID, projectID, sessionID, p string, r io.Reader, size int64, contentType string) error {
	_ = ctx
	if err := validateStorePath(p); err != nil {
		return err
	}
	projectID, sessionID, logicalPath := scopeAndLogicalPathFromStorePath(projectID, sessionID, p)
	scopeRoot, err := s.scopeRoot(agentID, projectID, sessionID)
	if err != nil {
		return err
	}
	if sessionID != "" && projectID != "" {
		if err := s.ensureProjectSessionDir(agentID, projectID, sessionID); err != nil {
			return err
		}
	} else if err := os.MkdirAll(scopeRoot, 0o755); err != nil {
		return err
	}
	target, err := directFSResolveUserPath(scopeRoot, logicalPath)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), ".fastclaw-directfs-tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := io.Copy(tmp, r); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, target); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func (s *DirectFSStore) Get(ctx context.Context, agentID, projectID, sessionID, p string) (io.ReadCloser, error) {
	_ = ctx
	resolved, err := s.resolveRead(agentID, projectID, sessionID, p)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(resolved.path)
	if err != nil {
		return nil, directFSMapFileErr(err)
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, directFSMapFileErr(err)
	}
	if info.IsDir() {
		_ = f.Close()
		return nil, ErrNotFound
	}
	return f, nil
}

func (s *DirectFSStore) Stat(ctx context.Context, agentID, projectID, sessionID, p string) (*ObjectInfo, error) {
	_ = ctx
	resolved, err := s.resolveRead(agentID, projectID, sessionID, p)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(resolved.path)
	if err != nil {
		return nil, directFSMapFileErr(err)
	}
	if info.IsDir() {
		return nil, ErrNotFound
	}
	return directFSObjectInfo(resolved.displayPath, info), nil
}

func (s *DirectFSStore) List(ctx context.Context, agentID, projectID, sessionID string) ([]ObjectInfo, error) {
	_ = ctx
	switch {
	case projectID != "" && sessionID != "":
		return s.listProjectSessionTree(agentID, projectID, sessionID, "")
	case projectID != "":
		return s.listProjectRoot(agentID, projectID, "")
	case sessionID != "":
		return s.listScope(agentID, "", sessionID, "")
	default:
		return s.listAgentTree(agentID)
	}
}

func (s *DirectFSStore) Delete(ctx context.Context, agentID, projectID, sessionID, p string) error {
	_ = ctx
	if err := validateStorePath(p); err != nil {
		return err
	}
	resolved, err := s.resolveRead(agentID, projectID, sessionID, p)
	if err != nil {
		return err
	}
	if err := os.Remove(resolved.path); err != nil {
		return directFSMapFileErr(err)
	}
	s.pruneEmptyParents(resolved.scopeRoot)
	return nil
}

func (s *DirectFSStore) Move(ctx context.Context, agentID, fromProjectID, fromSessionID, toProjectID, toSessionID string) error {
	if fromSessionID == "" || toSessionID == "" {
		return nil
	}
	source, err := s.scopeRoot(agentID, fromProjectID, fromSessionID)
	if err != nil {
		return err
	}
	dest, err := s.scopeRoot(agentID, toProjectID, toSessionID)
	if err != nil {
		return err
	}
	release, err := s.lockScopes(ctx, source, dest)
	if err != nil {
		return err
	}
	defer release()
	sourceInfo, err := os.Stat(source)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if !sourceInfo.IsDir() {
		return ErrNotFound
	}
	if nonEmpty, err := directFSDirHasUserFiles(dest); err != nil {
		return err
	} else if nonEmpty {
		return ErrMoveDestinationExists
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	if err := os.RemoveAll(dest); err != nil && !os.IsNotExist(err) {
		return err
	}
	return os.Rename(source, dest)
}

func (s *DirectFSStore) SignedURL(ctx context.Context, agentID, projectID, sessionID, p string, ttl time.Duration) (string, error) {
	return "", ErrSignedURLUnsupported
}

func (s *DirectFSStore) SkillStorageMode() SkillStorageMode {
	return SkillStorageSharedHome
}

func (s *DirectFSStore) RuntimeView(ctx context.Context, view ViewRef) (RuntimeView, error) {
	root, err := s.viewRoot(view)
	if err != nil {
		return RuntimeView{}, err
	}
	if view.Kind == ViewKindProjectTree && view.SessionID != "" {
		if err := s.ensureProjectSessionDir(view.AgentID, view.ProjectID, view.SessionID); err != nil {
			return RuntimeView{}, err
		}
	} else if err := os.MkdirAll(root, 0o755); err != nil {
		return RuntimeView{}, err
	}
	rev, err := s.CurrentViewRevision(ctx, view.AgentID, view.ProjectID, view.SessionID)
	if err != nil {
		return RuntimeView{}, err
	}
	return RuntimeView{
		View:      view,
		Root:      root,
		Workdir:   s.runtimeViewWorkdir(view),
		Revision:  rev.Revision,
		Watermark: rev.Watermark,
		Mode:      RuntimeViewDirect,
	}, nil
}

func (s *DirectFSStore) runtimeViewWorkdir(view ViewRef) string {
	if view.Kind == ViewKindProjectTree && view.SessionID != "" {
		return directFSEncodeSegment(view.SessionID)
	}
	return ""
}

func (s *DirectFSStore) BackendName() string {
	return "directfs"
}

func (s *DirectFSStore) Close() error {
	return nil
}

var _ WorkspaceBackend = (*DirectFSStore)(nil)
