package workspace

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/config"
	"github.com/fastclaw-ai/fastclaw/internal/logx"
	"github.com/fastclaw-ai/fastclaw/internal/store"
)

type CatalogBackedStore struct {
	service      *FileService
	materializer *Materializer
	snapshots    *snapshotWorker
}

func NewCatalogBackedStore(service *FileService, materializer *Materializer) *CatalogBackedStore {
	return &CatalogBackedStore{service: service, materializer: materializer}
}

func newCatalogBackedStore(service *FileService, materializer *Materializer, snapshots *snapshotWorker) *CatalogBackedStore {
	return &CatalogBackedStore{service: service, materializer: materializer, snapshots: snapshots}
}

func (s *CatalogBackedStore) Put(ctx context.Context, agentID, projectID, sessionID, p string, r io.Reader, size int64, contentType string) error {
	if err := validateStorePath(p); err != nil {
		return err
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	projectID, sessionID, logicalPath := scopeAndLogicalPathFromStorePath(projectID, sessionID, p)
	logx.Debug(ctx, "workspace put requested", "agent_id", agentID, "project_id", projectID, "session_id", sessionID, "path", p, "logical_path", logicalPath, "bytes", len(data), "content_type", contentType)
	_, err = s.service.Upload(ctx, scopeForIDs(agentID, projectID, sessionID), logicalPath, data, contentType)
	if err != nil {
		logx.Warn(ctx, "workspace put failed", "agent_id", agentID, "project_id", projectID, "session_id", sessionID, "path", p, "logical_path", logicalPath, "bytes", len(data), "error", err)
	} else {
		logx.Debug(ctx, "workspace put complete", "agent_id", agentID, "project_id", projectID, "session_id", sessionID, "path", p, "logical_path", logicalPath, "bytes", len(data))
	}
	return err
}

func (s *CatalogBackedStore) Get(ctx context.Context, agentID, projectID, sessionID, p string) (io.ReadCloser, error) {
	if err := validateStorePath(p); err != nil {
		return nil, err
	}
	if projectID == "" && sessionID == "" {
		if file, rc, err := s.openAgentTreePath(ctx, agentID, p); err == nil {
			logx.Debug(ctx, "workspace get complete", "agent_id", agentID, "project_id", file.ProjectID, "session_id", file.SessionID, "logical_path", file.LogicalPath, "file_id", file.ID, "bytes", file.SizeBytes, "content_type", file.ContentType)
			return rc, nil
		} else if !errors.Is(err, ErrNotFound) {
			return nil, err
		}
	}
	projectID, sessionID, p = scopeAndLogicalPathFromStorePath(projectID, sessionID, p)
	view := viewForIDs(agentID, projectID, sessionID)
	logx.Debug(ctx, "workspace get requested", "agent_id", agentID, "project_id", projectID, "session_id", sessionID, "logical_path", p)
	file, err := s.service.ResolveByLogicalPath(ctx, view, p)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			logx.Debug(ctx, "workspace get resolve missed", "agent_id", agentID, "project_id", projectID, "session_id", sessionID, "logical_path", p, "error", err)
		} else {
			logx.Warn(ctx, "workspace get resolve failed", "agent_id", agentID, "project_id", projectID, "session_id", sessionID, "logical_path", p, "error", err)
		}
		return nil, err
	}
	_, rc, err := s.service.OpenFile(ctx, file.ID)
	if err != nil {
		logx.Warn(ctx, "workspace get open failed", "agent_id", agentID, "project_id", projectID, "session_id", sessionID, "logical_path", p, "file_id", file.ID, "error", err)
	} else {
		logx.Debug(ctx, "workspace get complete", "agent_id", agentID, "project_id", projectID, "session_id", sessionID, "logical_path", p, "file_id", file.ID, "bytes", file.SizeBytes, "content_type", file.ContentType)
	}
	return rc, err
}

func (s *CatalogBackedStore) Stat(ctx context.Context, agentID, projectID, sessionID, p string) (*ObjectInfo, error) {
	if err := validateStorePath(p); err != nil {
		return nil, err
	}
	if projectID == "" && sessionID == "" {
		if file, err := s.resolveAgentTreePath(ctx, agentID, p); err == nil {
			return &ObjectInfo{
				Path:        legacyPathForFile(file, ViewRef{Kind: ViewKindAgentTree, AgentID: agentID}),
				Size:        file.SizeBytes,
				ContentType: file.ContentType,
				ModTime:     file.UpdatedAt.UTC(),
			}, nil
		} else if !errors.Is(err, ErrNotFound) {
			return nil, err
		}
	}
	projectID, sessionID, p = scopeAndLogicalPathFromStorePath(projectID, sessionID, p)
	view := viewForIDs(agentID, projectID, sessionID)
	file, err := s.service.ResolveByLogicalPath(ctx, view, p)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			logx.Debug(ctx, "workspace stat missed", "agent_id", agentID, "project_id", projectID, "session_id", sessionID, "logical_path", p, "error", err)
		} else {
			logx.Warn(ctx, "workspace stat failed", "agent_id", agentID, "project_id", projectID, "session_id", sessionID, "logical_path", p, "error", err)
		}
		return nil, err
	}
	logx.Debug(ctx, "workspace stat complete", "agent_id", agentID, "project_id", projectID, "session_id", sessionID, "logical_path", p, "file_id", file.ID, "bytes", file.SizeBytes, "content_type", file.ContentType)
	return &ObjectInfo{
		Path:        legacyPathForFile(file, view),
		Size:        file.SizeBytes,
		ContentType: file.ContentType,
		ModTime:     file.UpdatedAt.UTC(),
	}, nil
}

func (s *CatalogBackedStore) List(ctx context.Context, agentID, projectID, sessionID string) ([]ObjectInfo, error) {
	view := viewForIDs(agentID, projectID, sessionID)
	_, files, err := s.service.ListView(ctx, view)
	if err != nil {
		logx.Warn(ctx, "workspace list failed", "agent_id", agentID, "project_id", projectID, "session_id", sessionID, "error", err)
		return nil, err
	}
	logx.Debug(ctx, "workspace list complete", "agent_id", agentID, "project_id", projectID, "session_id", sessionID, "files", len(files))
	out := make([]ObjectInfo, 0, len(files))
	for _, file := range files {
		out = append(out, ObjectInfo{
			Path:        legacyPathForFile(&file, view),
			Size:        file.SizeBytes,
			ContentType: file.ContentType,
			ModTime:     file.UpdatedAt.UTC(),
		})
	}
	return out, nil
}

func (s *CatalogBackedStore) Delete(ctx context.Context, agentID, projectID, sessionID, p string) error {
	if err := validateStorePath(p); err != nil {
		return err
	}
	if projectID == "" && sessionID == "" {
		if file, err := s.resolveAgentTreePath(ctx, agentID, p); err == nil {
			err = s.service.DeleteFile(ctx, file.ID)
			if err != nil {
				logx.Warn(ctx, "workspace delete failed", "agent_id", agentID, "project_id", file.ProjectID, "session_id", file.SessionID, "logical_path", file.LogicalPath, "file_id", file.ID, "error", err)
			} else {
				logx.Debug(ctx, "workspace delete complete", "agent_id", agentID, "project_id", file.ProjectID, "session_id", file.SessionID, "logical_path", file.LogicalPath, "file_id", file.ID)
			}
			return err
		} else if !errors.Is(err, ErrNotFound) {
			return err
		}
	}
	projectID, sessionID, p = scopeAndLogicalPathFromStorePath(projectID, sessionID, p)
	view := viewForIDs(agentID, projectID, sessionID)
	file, err := s.service.ResolveByLogicalPath(ctx, view, p)
	if err != nil {
		logx.Warn(ctx, "workspace delete resolve failed", "agent_id", agentID, "project_id", projectID, "session_id", sessionID, "logical_path", p, "error", err)
		return err
	}
	err = s.service.DeleteFile(ctx, file.ID)
	if err != nil {
		logx.Warn(ctx, "workspace delete failed", "agent_id", agentID, "project_id", projectID, "session_id", sessionID, "logical_path", p, "file_id", file.ID, "error", err)
	} else {
		logx.Debug(ctx, "workspace delete complete", "agent_id", agentID, "project_id", projectID, "session_id", sessionID, "logical_path", p, "file_id", file.ID)
	}
	return err
}

func (s *CatalogBackedStore) Move(ctx context.Context, agentID, fromProjectID, fromSessionID, toProjectID, toSessionID string) error {
	return s.service.MoveScope(ctx, agentID, fromProjectID, fromSessionID, toProjectID, toSessionID)
}

func (s *CatalogBackedStore) SignedURL(ctx context.Context, agentID, projectID, sessionID, path string, ttl time.Duration) (string, error) {
	return "", ErrSignedURLUnsupported
}

func (s *CatalogBackedStore) SkillStorageMode() SkillStorageMode {
	return SkillStorageWorkspaceBundles
}

func (s *CatalogBackedStore) openAgentTreePath(ctx context.Context, agentID, p string) (*FileRecord, io.ReadCloser, error) {
	file, err := s.resolveAgentTreePath(ctx, agentID, p)
	if err != nil {
		return nil, nil, err
	}
	_, rc, err := s.service.OpenFile(ctx, file.ID)
	return file, rc, err
}

func (s *CatalogBackedStore) resolveAgentTreePath(ctx context.Context, agentID, p string) (*FileRecord, error) {
	for _, candidate := range agentTreePathCandidates(p) {
		file, err := s.service.ResolveByLogicalPath(ctx, viewForIDs(agentID, candidate.projectID, candidate.sessionID), candidate.logicalPath)
		if err == nil {
			return file, nil
		}
		if !errors.Is(err, ErrNotFound) {
			return nil, err
		}
	}
	return nil, ErrNotFound
}

type agentTreePathCandidate struct {
	projectID   string
	sessionID   string
	logicalPath string
}

func agentTreePathCandidates(p string) []agentTreePathCandidate {
	projectID, sessionID, logicalPath := scopeAndLogicalPathFromStorePath("", "", p)
	out := []agentTreePathCandidate{{projectID: projectID, sessionID: sessionID, logicalPath: logicalPath}}
	clean := filepath.ToSlash(strings.Trim(strings.TrimSpace(p), "/"))
	if rest, ok := strings.CutPrefix(clean, "projects/"); ok {
		if pid, afterProject, hasProjectPath := strings.Cut(rest, "/"); hasProjectPath {
			if sid, lp, hasSessionPath := strings.Cut(afterProject, "/"); hasSessionPath {
				candidate := agentTreePathCandidate{projectID: pid, sessionID: sid, logicalPath: lp}
				if candidate != out[0] {
					out = append([]agentTreePathCandidate{candidate}, out...)
				}
			}
		}
	}
	return out
}

func validateStorePath(p string) error {
	p = strings.TrimSpace(p)
	if p == "" || filepath.IsAbs(p) || strings.HasPrefix(p, "/") {
		return fmt.Errorf("workspace: invalid path %q", p)
	}
	slashPath := filepath.ToSlash(p)
	for _, part := range strings.Split(slashPath, "/") {
		if part == ".." {
			return fmt.Errorf("workspace: invalid path %q", p)
		}
	}
	clean := path.Clean(slashPath)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.Contains(clean, "/../") {
		return fmt.Errorf("workspace: invalid path %q", p)
	}
	return nil
}

func (s *CatalogBackedStore) LocalScopeDir(agentID, projectID, sessionID string) (string, bool) {
	if s.materializer == nil {
		return "", false
	}
	root, _, err := s.MaterializeScope(context.Background(), agentID, projectID, sessionID)
	if err != nil {
		return "", false
	}
	if projectID != "" && sessionID != "" {
		return filepath.Join(root, sessionID), true
	}
	return root, true
}

func (s *CatalogBackedStore) MaterializeScope(ctx context.Context, agentID, projectID, sessionID string) (string, int64, error) {
	if s.materializer == nil {
		return "", 0, ErrNotFound
	}
	return s.materializer.Materialize(ctx, viewForIDs(agentID, projectID, sessionID))
}

func (s *CatalogBackedStore) RuntimeView(ctx context.Context, view ViewRef) (RuntimeView, error) {
	if s.materializer == nil {
		return RuntimeView{}, ErrNotFound
	}
	root, revision, err := s.materializer.Materialize(ctx, view)
	if err != nil {
		return RuntimeView{}, err
	}
	current := ViewRevision{ViewRef: view, Revision: revision}
	latest, err := s.service.CurrentViewRevision(ctx, view)
	if err != nil {
		return RuntimeView{}, err
	}
	current.Watermark = latest.Watermark
	if latest.Revision == revision {
		current = latest
	}
	return RuntimeView{
		View:      view,
		Root:      root,
		Workdir:   runtimeViewWorkdir(view),
		Revision:  current.Revision,
		Watermark: current.Watermark,
		Mode:      RuntimeViewMaterialized,
	}, nil
}

func (s *CatalogBackedStore) CurrentViewRevision(ctx context.Context, agentID, projectID, sessionID string) (ViewRevision, error) {
	return s.service.CurrentViewRevision(ctx, viewForIDs(agentID, projectID, sessionID))
}

func (s *CatalogBackedStore) BackendName() string {
	return "catalog"
}

func (s *CatalogBackedStore) Close() error {
	if s == nil || s.snapshots == nil {
		return nil
	}
	s.snapshots.Close()
	return nil
}

type WorkspaceRuntime struct {
	Backend      WorkspaceBackend
	Files        *FileService
	Store        Store
	Materializer *Materializer
	Archive      *SessionArchiveManager
	snapshots    *snapshotWorker
}

func NewRuntime(st store.Store, blobStore BlobStore, materializedRoot string) (*WorkspaceRuntime, error) {
	if err := ConfigurePersistencePolicy(context.Background(), st); err != nil {
		return nil, err
	}
	catalog, err := NewCatalogStore(st)
	if err != nil {
		return nil, err
	}
	files := NewFileService(catalog, blobStore)
	materializer := NewMaterializer(materializedRoot, files)
	worker := newSnapshotWorker(materializer)
	files.SetSnapshotWorker(worker)
	backend := newCatalogBackedStore(files, materializer, worker)
	return &WorkspaceRuntime{
		Backend:      backend,
		Files:        files,
		Store:        backend,
		Materializer: materializer,
		snapshots:    worker,
	}, nil
}

func NewRuntimeFromConfig(
	ctx context.Context,
	st store.Store,
	cfg config.WorkspaceStoreCfg,
	objectStoreCfg config.ObjectStoreCfg,
	homeDir string,
) (*WorkspaceRuntime, error) {
	_ = ctx
	switch strings.ToLower(strings.TrimSpace(cfg.Type)) {
	case "catalog":
		blobStore, err := NewConfiguredBlobStore(objectStoreCfg, filepath.Join(homeDir, "blobs"))
		if err != nil {
			return nil, fmt.Errorf("open workspace blob store: %w", err)
		}
		materializedRoot := filepath.Join(homeDir, "workspace-materialized")
		return NewRuntime(st, blobStore, materializedRoot)
	case "", "directfs":
		if strings.TrimSpace(cfg.Root) == "" {
			cfg.Root = filepath.Join(homeDir, "workspace-store")
		}
		backend, err := NewDirectFSStore(cfg.Root)
		if err != nil {
			return nil, fmt.Errorf("open directfs workspace store: %w", err)
		}
		return &WorkspaceRuntime{
			Backend: backend,
			Store:   backend,
		}, nil
	default:
		return nil, fmt.Errorf("unsupported workspace store type %q", cfg.Type)
	}
}

func (r *WorkspaceRuntime) ConfigureSessionArchive(
	cfg config.SessionArchiveCfg,
	workspaceRoot string,
	st store.Store,
	objectStore BlobStore,
	bucket string,
) error {
	if r == nil {
		return nil
	}
	scoper, _ := r.Store.(SessionScoper)
	if err := validateArchiveConfig(cfg, workspaceRoot, objectStore, scoper); err != nil {
		return err
	}
	r.Archive = NewSessionArchiveManager(SessionArchiveOptions{
		Config:        cfg,
		WorkspaceRoot: workspaceRoot,
		Store:         st,
		Scoper:        scoper,
		BlobStore:     objectStore,
		Bucket:        bucket,
	})
	return nil
}

func (r *WorkspaceRuntime) Close() {
	if r == nil {
		return
	}
	if r.Backend != nil {
		_ = r.Backend.Close()
		return
	}
	if r.snapshots != nil {
		r.snapshots.Close()
	}
}

func (s *CatalogBackedStore) debugString() string {
	return fmt.Sprintf("catalog-backed workspace")
}
