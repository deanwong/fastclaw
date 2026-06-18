package workspace

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/requestctx"
	"github.com/fastclaw-ai/fastclaw/internal/store"
)

type CatalogBackedStore struct {
	service      *FileService
	materializer *Materializer
}

func NewCatalogBackedStore(service *FileService, materializer *Materializer) *CatalogBackedStore {
	return &CatalogBackedStore{service: service, materializer: materializer}
}

func (s *CatalogBackedStore) Put(ctx context.Context, agentID, projectID, sessionID, p string, r io.Reader, size int64, contentType string) error {
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	projectID, sessionID, logicalPath := scopeAndLogicalPathFromStorePath(projectID, sessionID, p)
	slog.Debug("workspace put requested", requestctx.WithAttrs(ctx, "agent_id", agentID, "project_id", projectID, "session_id", sessionID, "path", p, "logical_path", logicalPath, "bytes", len(data), "content_type", contentType)...)
	_, err = s.service.Upload(ctx, scopeForIDs(agentID, projectID, sessionID), logicalPath, data, contentType)
	if err != nil {
		slog.Warn("workspace put failed", requestctx.WithAttrs(ctx, "agent_id", agentID, "project_id", projectID, "session_id", sessionID, "path", p, "logical_path", logicalPath, "bytes", len(data), "error", err)...)
	} else {
		slog.Debug("workspace put complete", requestctx.WithAttrs(ctx, "agent_id", agentID, "project_id", projectID, "session_id", sessionID, "path", p, "logical_path", logicalPath, "bytes", len(data))...)
	}
	return err
}

func (s *CatalogBackedStore) Get(ctx context.Context, agentID, projectID, sessionID, p string) (io.ReadCloser, error) {
	projectID, sessionID, p = scopeAndLogicalPathFromStorePath(projectID, sessionID, p)
	view := viewForIDs(agentID, projectID, sessionID)
	slog.Debug("workspace get requested", requestctx.WithAttrs(ctx, "agent_id", agentID, "project_id", projectID, "session_id", sessionID, "logical_path", p)...)
	file, err := s.service.ResolveByLogicalPath(ctx, view, p)
	if err != nil {
		attrs := requestctx.WithAttrs(ctx, "agent_id", agentID, "project_id", projectID, "session_id", sessionID, "logical_path", p, "error", err)
		if errors.Is(err, ErrNotFound) {
			slog.Debug("workspace get resolve missed", attrs...)
		} else {
			slog.Warn("workspace get resolve failed", attrs...)
		}
		return nil, err
	}
	_, rc, err := s.service.OpenFile(ctx, file.ID)
	if err != nil {
		slog.Warn("workspace get open failed", requestctx.WithAttrs(ctx, "agent_id", agentID, "project_id", projectID, "session_id", sessionID, "logical_path", p, "file_id", file.ID, "error", err)...)
	} else {
		slog.Debug("workspace get complete", requestctx.WithAttrs(ctx, "agent_id", agentID, "project_id", projectID, "session_id", sessionID, "logical_path", p, "file_id", file.ID, "bytes", file.SizeBytes, "content_type", file.ContentType)...)
	}
	return rc, err
}

func (s *CatalogBackedStore) Stat(ctx context.Context, agentID, projectID, sessionID, p string) (*ObjectInfo, error) {
	projectID, sessionID, p = scopeAndLogicalPathFromStorePath(projectID, sessionID, p)
	view := viewForIDs(agentID, projectID, sessionID)
	file, err := s.service.ResolveByLogicalPath(ctx, view, p)
	if err != nil {
		attrs := requestctx.WithAttrs(ctx, "agent_id", agentID, "project_id", projectID, "session_id", sessionID, "logical_path", p, "error", err)
		if errors.Is(err, ErrNotFound) {
			slog.Debug("workspace stat missed", attrs...)
		} else {
			slog.Warn("workspace stat failed", attrs...)
		}
		return nil, err
	}
	slog.Debug("workspace stat complete", requestctx.WithAttrs(ctx, "agent_id", agentID, "project_id", projectID, "session_id", sessionID, "logical_path", p, "file_id", file.ID, "bytes", file.SizeBytes, "content_type", file.ContentType)...)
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
		slog.Warn("workspace list failed", requestctx.WithAttrs(ctx, "agent_id", agentID, "project_id", projectID, "session_id", sessionID, "error", err)...)
		return nil, err
	}
	slog.Debug("workspace list complete", requestctx.WithAttrs(ctx, "agent_id", agentID, "project_id", projectID, "session_id", sessionID, "files", len(files))...)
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
	projectID, sessionID, p = scopeAndLogicalPathFromStorePath(projectID, sessionID, p)
	view := viewForIDs(agentID, projectID, sessionID)
	file, err := s.service.ResolveByLogicalPath(ctx, view, p)
	if err != nil {
		slog.Warn("workspace delete resolve failed", requestctx.WithAttrs(ctx, "agent_id", agentID, "project_id", projectID, "session_id", sessionID, "logical_path", p, "error", err)...)
		return err
	}
	err = s.service.DeleteFile(ctx, file.ID)
	if err != nil {
		slog.Warn("workspace delete failed", requestctx.WithAttrs(ctx, "agent_id", agentID, "project_id", projectID, "session_id", sessionID, "logical_path", p, "file_id", file.ID, "error", err)...)
	} else {
		slog.Debug("workspace delete complete", requestctx.WithAttrs(ctx, "agent_id", agentID, "project_id", projectID, "session_id", sessionID, "logical_path", p, "file_id", file.ID)...)
	}
	return err
}

func (s *CatalogBackedStore) Move(ctx context.Context, agentID, fromProjectID, fromSessionID, toProjectID, toSessionID string) error {
	return s.service.MoveScope(ctx, agentID, fromProjectID, fromSessionID, toProjectID, toSessionID)
}

func (s *CatalogBackedStore) SignedURL(ctx context.Context, agentID, projectID, sessionID, path string, ttl time.Duration) (string, error) {
	return "", ErrSignedURLUnsupported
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

type WorkspaceRuntime struct {
	Files        *FileService
	Store        Store
	Materializer *Materializer
	snapshots    *snapshotWorker
}

func NewRuntime(st store.Store, blobStore BlobStore, materializedRoot string) (*WorkspaceRuntime, error) {
	catalog, err := NewCatalogStore(st)
	if err != nil {
		return nil, err
	}
	files := NewFileService(catalog, blobStore)
	materializer := NewMaterializer(materializedRoot, files)
	worker := newSnapshotWorker(materializer)
	files.SetSnapshotWorker(worker)
	return &WorkspaceRuntime{
		Files:        files,
		Store:        NewCatalogBackedStore(files, materializer),
		Materializer: materializer,
		snapshots:    worker,
	}, nil
}

func (r *WorkspaceRuntime) Close() {
	if r == nil || r.snapshots == nil {
		return
	}
	r.snapshots.Close()
}

func (s *CatalogBackedStore) debugString() string {
	return fmt.Sprintf("catalog-backed workspace")
}
