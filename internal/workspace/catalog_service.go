package workspace

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/logx"
)

type FileService struct {
	catalog   *CatalogStore
	blobs     BlobStore
	snapshots *snapshotWorker
}

func NewFileService(catalog *CatalogStore, blobs BlobStore) *FileService {
	return &FileService{catalog: catalog, blobs: blobs}
}

func (s *FileService) SetSnapshotWorker(worker *snapshotWorker) {
	s.snapshots = worker
}

func (s *FileService) Upload(ctx context.Context, scope ScopeRef, logicalPath string, data []byte, contentType string) (*FileRecord, error) {
	logicalPath = normalizeLogicalPath(logicalPath)
	if logicalPath == "" {
		return nil, errors.New("workspace: logical path required")
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	logx.Debug(ctx, "workspace catalog upload requested", "agent_id", scope.AgentID, "scope_kind", string(scope.Kind), "project_id", scope.ProjectID, "session_id", scope.SessionID, "logical_path", logicalPath, "filename", filepath.Base(logicalPath), "bytes", len(data), "content_type", contentType)
	sha := hashBytes(data)
	now := nowUTC()
	fileID := nextID("wf")
	blobID := nextID("wb")

	tx, err := s.catalog.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	existing, err := s.catalog.findAnyFileByScopePath(ctx, tx, scope, logicalPath)
	if err != nil && err != sql.ErrNoRows {
		return nil, err
	}
	if existing != nil {
		fileID = existing.ID
		blobID = existing.CurrentBlobID
	}
	storageKey := blobStorageKey(scope, logicalPath, fileID)
	if existing != nil {
		blob, err := s.catalog.getBlobByIDTx(ctx, tx, blobID)
		if err != nil {
			return nil, fmt.Errorf("workspace: get current blob %s: %w", blobID, err)
		}
		if blob.StorageKey != "" {
			storageKey = blob.StorageKey
		}
	}
	writeInfo, err := s.blobs.PutBlob(ctx, storageKey, bytes.NewReader(data), int64(len(data)), contentType)
	if err != nil {
		logx.Warn(ctx, "workspace catalog blob put failed", "agent_id", scope.AgentID, "scope_kind", string(scope.Kind), "project_id", scope.ProjectID, "session_id", scope.SessionID, "logical_path", logicalPath, "filename", filepath.Base(logicalPath), "storage_key", storageKey, "bytes", len(data), "error", err)
		return nil, err
	}
	etag := blobWriteETag(writeInfo)
	backendVersionID := blobWriteBackendVersionID(writeInfo)
	if existing == nil {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO workspace_blobs (id, storage_key, size_bytes, content_type, sha256, etag, backend_version_id, created_at, updated_at)
			 VALUES (`+s.catalog.ph(1)+`, `+s.catalog.ph(2)+`, `+s.catalog.ph(3)+`, `+s.catalog.ph(4)+`, `+s.catalog.ph(5)+`, `+s.catalog.ph(6)+`, `+s.catalog.ph(7)+`, `+s.catalog.ph(8)+`, `+s.catalog.ph(9)+`)`,
			blobID, storageKey, int64(len(data)), contentType, sha, etag, backendVersionID, now, now); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO workspace_files (id, agent_id, scope_kind, project_id, session_id, logical_path, display_name, current_blob_id, created_at, updated_at, deleted_at)
			 VALUES (`+s.catalog.ph(1)+`, `+s.catalog.ph(2)+`, `+s.catalog.ph(3)+`, `+s.catalog.ph(4)+`, `+s.catalog.ph(5)+`, `+s.catalog.ph(6)+`, `+s.catalog.ph(7)+`, `+s.catalog.ph(8)+`, `+s.catalog.ph(9)+`, `+s.catalog.ph(10)+`, NULL)`,
			fileID, scope.AgentID, string(scope.Kind), scope.ProjectID, scope.SessionID, logicalPath, displayNameForPath(logicalPath), blobID, now, now); err != nil {
			return nil, err
		}
	} else {
		if _, err := tx.ExecContext(ctx,
			`UPDATE workspace_blobs
			 SET size_bytes = `+s.catalog.ph(1)+`, content_type = `+s.catalog.ph(2)+`, sha256 = `+s.catalog.ph(3)+`,
			     etag = `+s.catalog.ph(4)+`, backend_version_id = `+s.catalog.ph(5)+`, updated_at = `+s.catalog.ph(6)+`
			 WHERE id = `+s.catalog.ph(7),
			int64(len(data)), contentType, sha, etag, backendVersionID, now, blobID); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE workspace_files
			 SET current_blob_id = `+s.catalog.ph(1)+`, display_name = `+s.catalog.ph(2)+`, updated_at = `+s.catalog.ph(3)+`, deleted_at = NULL
			 WHERE id = `+s.catalog.ph(4),
			blobID, displayNameForPath(logicalPath), now, existing.ID); err != nil {
			return nil, err
		}
	}
	revision, err := s.catalog.IncrementHead(ctx, tx, scope)
	if err != nil {
		return nil, err
	}
	if err := s.catalog.appendEvent(ctx, tx, scope, revision, fileID, EventTypeUpsert); err != nil {
		return nil, err
	}
	for _, agg := range aggregateScopesFor(scope) {
		aggRev, err := s.catalog.IncrementHead(ctx, tx, agg)
		if err != nil {
			return nil, err
		}
		if err := s.catalog.appendEvent(ctx, tx, agg, aggRev, fileID, EventTypeUpsert); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	s.enqueueSnapshotViews(append([]ScopeRef{scope}, aggregateScopesFor(scope)...))
	logx.Debug(ctx, "workspace catalog upload complete", "agent_id", scope.AgentID, "scope_kind", string(scope.Kind), "project_id", scope.ProjectID, "session_id", scope.SessionID, "logical_path", logicalPath, "filename", filepath.Base(logicalPath), "file_id", fileID, "blob_id", blobID, "storage_key", storageKey, "bytes", len(data), "content_type", contentType)
	return s.catalog.getFileByID(ctx, fileID)
}

func blobWriteETag(info *BlobWriteInfo) string {
	if info == nil {
		return ""
	}
	return info.ETag
}

func blobWriteBackendVersionID(info *BlobWriteInfo) string {
	if info == nil {
		return ""
	}
	return info.VersionID
}

func (s *FileService) ListView(ctx context.Context, view ViewRef) (int64, []FileRecord, error) {
	rev, err := s.CurrentViewRevision(ctx, view)
	if err != nil {
		return 0, nil, err
	}
	files, err := s.catalog.listFilesForView(ctx, view)
	if err != nil {
		return 0, nil, err
	}
	return rev.Revision, files, nil
}

func (s *FileService) CurrentViewRevision(ctx context.Context, view ViewRef) (ViewRevision, error) {
	var (
		revision  int64
		watermark time.Time
	)
	for _, scope := range viewScopes(view) {
		head, err := s.catalog.GetHead(ctx, scope)
		if err != nil {
			return ViewRevision{}, err
		}
		if head.Revision > revision {
			revision = head.Revision
		}
		if head.UpdatedAt.After(watermark) {
			watermark = head.UpdatedAt
		}
	}
	return ViewRevision{
		ViewRef:   view,
		Revision:  revision,
		Watermark: watermark.UTC(),
	}, nil
}

func (s *FileService) GetFile(ctx context.Context, fileID string) (*FileRecord, *BlobRecord, error) {
	file, err := s.catalog.getFileByID(ctx, fileID)
	if err != nil {
		return nil, nil, err
	}
	blob, err := s.catalog.getBlobByID(ctx, file.CurrentBlobID)
	if err != nil {
		return nil, nil, err
	}
	return file, blob, nil
}

func (s *FileService) OpenFile(ctx context.Context, fileID string) (*FileRecord, io.ReadCloser, error) {
	file, blob, err := s.GetFile(ctx, fileID)
	if err != nil {
		return nil, nil, err
	}
	logx.Debug(ctx, "workspace catalog open requested", "agent_id", file.AgentID, "scope_kind", string(file.ScopeKind), "project_id", file.ProjectID, "session_id", file.SessionID, "logical_path", file.LogicalPath, "filename", file.DisplayName, "file_id", file.ID, "blob_id", blob.ID, "storage_key", blob.StorageKey, "bytes", blob.SizeBytes)
	rc, err := s.blobs.GetBlob(ctx, blob.StorageKey, blob.BackendVersionID)
	if err != nil {
		logx.Warn(ctx, "workspace catalog blob get failed", "agent_id", file.AgentID, "scope_kind", string(file.ScopeKind), "project_id", file.ProjectID, "session_id", file.SessionID, "logical_path", file.LogicalPath, "filename", file.DisplayName, "file_id", file.ID, "blob_id", blob.ID, "storage_key", blob.StorageKey, "error", err)
		return nil, nil, err
	}
	logx.Debug(ctx, "workspace catalog open complete", "agent_id", file.AgentID, "scope_kind", string(file.ScopeKind), "project_id", file.ProjectID, "session_id", file.SessionID, "logical_path", file.LogicalPath, "filename", file.DisplayName, "file_id", file.ID, "blob_id", blob.ID, "bytes", blob.SizeBytes)
	return file, rc, nil
}

func (s *FileService) ResolveByLogicalPath(ctx context.Context, view ViewRef, logicalPath string) (*FileRecord, error) {
	logicalPath = normalizeLogicalPath(logicalPath)
	if logicalPath == "" {
		return nil, ErrNotFound
	}
	candidates := make([]ScopeRef, 0, 2)
	switch view.Kind {
	case ViewKindProjectTree:
		if view.SessionID != "" {
			prefix := view.SessionID + "/"
			if strings.HasPrefix(logicalPath, prefix) {
				candidates = append(candidates, ScopeRef{
					Kind:      ScopeKindProjectSession,
					AgentID:   view.AgentID,
					ProjectID: view.ProjectID,
					SessionID: view.SessionID,
				})
				logicalPath = strings.TrimPrefix(logicalPath, prefix)
			}
		}
		candidates = append(candidates,
			ScopeRef{Kind: ScopeKindProjectSession, AgentID: view.AgentID, ProjectID: view.ProjectID, SessionID: view.SessionID},
			ScopeRef{Kind: ScopeKindProjectRoot, AgentID: view.AgentID, ProjectID: view.ProjectID},
		)
	case ViewKindSession:
		candidates = append(candidates, ScopeRef{Kind: ScopeKindSession, AgentID: view.AgentID, SessionID: view.SessionID})
	default:
		candidates = append(candidates, ScopeRef{Kind: ScopeKindAgentRoot, AgentID: view.AgentID})
	}
	tx, err := s.catalog.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	for _, scope := range candidates {
		file, err := s.catalog.findFileByScopePath(ctx, tx, scope, logicalPath)
		if err == nil && file != nil {
			return file, nil
		}
	}
	return nil, ErrNotFound
}

func (s *FileService) DeleteFile(ctx context.Context, fileID string) error {
	file, err := s.catalog.getFileByID(ctx, fileID)
	if err != nil {
		return err
	}
	tx, err := s.catalog.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := nowUTC()
	if _, err := tx.ExecContext(ctx,
		`UPDATE workspace_files SET deleted_at = `+s.catalog.ph(1)+`, updated_at = `+s.catalog.ph(2)+` WHERE id = `+s.catalog.ph(3),
		now, now, fileID); err != nil {
		return err
	}
	scope := ScopeRef{Kind: file.ScopeKind, AgentID: file.AgentID, ProjectID: file.ProjectID, SessionID: file.SessionID}
	revision, err := s.catalog.IncrementHead(ctx, tx, scope)
	if err != nil {
		return err
	}
	if err := s.catalog.appendEvent(ctx, tx, scope, revision, fileID, EventTypeDelete); err != nil {
		return err
	}
	for _, agg := range aggregateScopesFor(scope) {
		aggRev, err := s.catalog.IncrementHead(ctx, tx, agg)
		if err != nil {
			return err
		}
		if err := s.catalog.appendEvent(ctx, tx, agg, aggRev, fileID, EventTypeDelete); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.enqueueSnapshotViews(append([]ScopeRef{scope}, aggregateScopesFor(scope)...))
	return nil
}

func (s *FileService) UpdateFile(ctx context.Context, fileID string, nextScope ScopeRef, logicalPath string) (*FileRecord, error) {
	logicalPath = normalizeLogicalPath(logicalPath)
	if logicalPath == "" {
		return nil, errors.New("workspace: logical path required")
	}
	file, err := s.catalog.getFileByID(ctx, fileID)
	if err != nil {
		return nil, err
	}
	currentScope := ScopeRef{
		Kind:      file.ScopeKind,
		AgentID:   file.AgentID,
		ProjectID: file.ProjectID,
		SessionID: file.SessionID,
	}
	if nextScope.AgentID == "" {
		nextScope.AgentID = file.AgentID
	}
	if nextScope.AgentID != file.AgentID {
		return nil, errors.New("workspace: agent mismatch")
	}
	sameScope := currentScope == nextScope
	samePath := file.LogicalPath == logicalPath
	if sameScope && samePath {
		return file, nil
	}

	tx, err := s.catalog.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	if existing, err := s.catalog.findFileByScopePath(ctx, tx, nextScope, logicalPath); err != nil && err != sql.ErrNoRows {
		return nil, err
	} else if existing != nil && existing.ID != fileID {
		return nil, fmt.Errorf("workspace: logical path already exists")
	}

	now := nowUTC()
	if _, err := tx.ExecContext(ctx,
		`UPDATE workspace_files
		 SET scope_kind = `+s.catalog.ph(1)+`, project_id = `+s.catalog.ph(2)+`, session_id = `+s.catalog.ph(3)+`,
		     logical_path = `+s.catalog.ph(4)+`, display_name = `+s.catalog.ph(5)+`, updated_at = `+s.catalog.ph(6)+`
		 WHERE id = `+s.catalog.ph(7),
		string(nextScope.Kind), nextScope.ProjectID, nextScope.SessionID, logicalPath, displayNameForPath(logicalPath), now, fileID); err != nil {
		return nil, err
	}

	if sameScope {
		revision, err := s.catalog.IncrementHead(ctx, tx, currentScope)
		if err != nil {
			return nil, err
		}
		if err := s.catalog.appendEvent(ctx, tx, currentScope, revision, fileID, EventTypeRename); err != nil {
			return nil, err
		}
		for _, agg := range aggregateScopesFor(currentScope) {
			aggRev, err := s.catalog.IncrementHead(ctx, tx, agg)
			if err != nil {
				return nil, err
			}
			if err := s.catalog.appendEvent(ctx, tx, agg, aggRev, fileID, EventTypeRename); err != nil {
				return nil, err
			}
		}
	} else {
		fromRev, err := s.catalog.IncrementHead(ctx, tx, currentScope)
		if err != nil {
			return nil, err
		}
		if err := s.catalog.appendEvent(ctx, tx, currentScope, fromRev, fileID, EventTypeMove); err != nil {
			return nil, err
		}
		toRev, err := s.catalog.IncrementHead(ctx, tx, nextScope)
		if err != nil {
			return nil, err
		}
		if err := s.catalog.appendEvent(ctx, tx, nextScope, toRev, fileID, EventTypeMove); err != nil {
			return nil, err
		}
		for _, agg := range aggregateScopesFor(currentScope) {
			aggRev, err := s.catalog.IncrementHead(ctx, tx, agg)
			if err != nil {
				return nil, err
			}
			if err := s.catalog.appendEvent(ctx, tx, agg, aggRev, fileID, EventTypeMove); err != nil {
				return nil, err
			}
		}
		for _, agg := range aggregateScopesFor(nextScope) {
			aggRev, err := s.catalog.IncrementHead(ctx, tx, agg)
			if err != nil {
				return nil, err
			}
			if err := s.catalog.appendEvent(ctx, tx, agg, aggRev, fileID, EventTypeMove); err != nil {
				return nil, err
			}
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if sameScope {
		s.enqueueSnapshotViews(append([]ScopeRef{currentScope}, aggregateScopesFor(currentScope)...))
	} else {
		scopes := append([]ScopeRef{currentScope, nextScope}, aggregateScopesFor(currentScope)...)
		scopes = append(scopes, aggregateScopesFor(nextScope)...)
		s.enqueueSnapshotViews(scopes)
	}
	return s.catalog.getFileByID(ctx, fileID)
}

func (s *FileService) MoveScope(ctx context.Context, agentID, fromProjectID, fromSessionID, toProjectID, toSessionID string) error {
	fromScope := scopeForIDs(agentID, fromProjectID, fromSessionID)
	toScope := scopeForIDs(agentID, toProjectID, toSessionID)
	if fromScope == toScope {
		return nil
	}
	tx, err := s.catalog.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := s.ensureMoveDestinationEmpty(ctx, tx, toScope); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx,
		`SELECT id FROM workspace_files WHERE agent_id = `+s.catalog.ph(1)+` AND scope_kind = `+s.catalog.ph(2)+` AND project_id = `+s.catalog.ph(3)+`
		  AND session_id = `+s.catalog.ph(4)+` AND deleted_at IS NULL`,
		agentID, string(fromScope.Kind), fromProjectID, fromSessionID)
	if err != nil {
		return err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return err
		}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return nil
	}
	now := nowUTC()
	for _, id := range ids {
		if _, err := tx.ExecContext(ctx,
			`UPDATE workspace_files SET scope_kind = `+s.catalog.ph(1)+`, project_id = `+s.catalog.ph(2)+`, session_id = `+s.catalog.ph(3)+`, updated_at = `+s.catalog.ph(4)+`
			 WHERE id = `+s.catalog.ph(5),
			string(toScope.Kind), toProjectID, toSessionID, now, id); err != nil {
			return err
		}
	}
	fromRev, err := s.catalog.IncrementHead(ctx, tx, fromScope)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := s.catalog.appendEvent(ctx, tx, fromScope, fromRev, id, EventTypeMove); err != nil {
			return err
		}
	}
	toRev, err := s.catalog.IncrementHead(ctx, tx, toScope)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := s.catalog.appendEvent(ctx, tx, toScope, toRev, id, EventTypeMove); err != nil {
			return err
		}
	}
	for _, agg := range aggregateScopesFor(fromScope) {
		aggRev, err := s.catalog.IncrementHead(ctx, tx, agg)
		if err != nil {
			return err
		}
		for _, id := range ids {
			if err := s.catalog.appendEvent(ctx, tx, agg, aggRev, id, EventTypeMove); err != nil {
				return err
			}
		}
	}
	for _, agg := range aggregateScopesFor(toScope) {
		aggRev, err := s.catalog.IncrementHead(ctx, tx, agg)
		if err != nil {
			return err
		}
		for _, id := range ids {
			if err := s.catalog.appendEvent(ctx, tx, agg, aggRev, id, EventTypeMove); err != nil {
				return err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	scopes := append([]ScopeRef{fromScope, toScope}, aggregateScopesFor(fromScope)...)
	scopes = append(scopes, aggregateScopesFor(toScope)...)
	s.enqueueSnapshotViews(scopes)
	return nil
}

func (s *FileService) Head(ctx context.Context, scope ScopeRef) (*HeadRecord, error) {
	return s.catalog.GetHead(ctx, scope)
}

func (s *FileService) Delta(ctx context.Context, scope ScopeRef, since int64) (int64, []FileDeltaEvent, error) {
	head, err := s.catalog.GetHead(ctx, scope)
	if err != nil {
		return 0, nil, err
	}
	events, err := s.catalog.listEvents(ctx, scope, since)
	if err != nil {
		return 0, nil, err
	}
	out := make([]FileDeltaEvent, 0, len(events))
	for _, event := range events {
		item := FileDeltaEvent{ScopeEventRecord: event}
		if event.EventType != EventTypeDelete {
			file, err := s.catalog.getFileByID(ctx, event.FileID)
			if err == nil {
				item.File = file
			}
		}
		out = append(out, item)
	}
	return head.Revision, out, nil
}

func sortFilesByPath(files []FileRecord) {
	sort.Slice(files, func(i, j int) bool {
		return filepath.ToSlash(files[i].LogicalPath) < filepath.ToSlash(files[j].LogicalPath)
	})
}

func (s *FileService) enqueueSnapshotViews(scopes []ScopeRef) {
	if s == nil || s.snapshots == nil {
		return
	}
	views := make([]ViewRef, 0, len(scopes)*2)
	for _, scope := range scopes {
		views = append(views, affectedViewsForScope(scope)...)
	}
	for _, view := range uniqueViews(views) {
		s.snapshots.Enqueue(view)
	}
}
