package workspace

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/google/uuid"

	"github.com/fastclaw-ai/fastclaw/internal/store"
)

type CatalogStore struct {
	db      *sql.DB
	dialect string
}

func NewCatalogStore(st store.Store) (*CatalogStore, error) {
	dbs, ok := st.(*store.DBStore)
	if !ok {
		return nil, fmt.Errorf("workspace catalog requires *store.DBStore")
	}
	return &CatalogStore{db: dbs.DB(), dialect: dbs.Dialect()}, nil
}

func (c *CatalogStore) ph(n int) string {
	if c.dialect == "postgres" {
		return fmt.Sprintf("$%d", n)
	}
	return "?"
}

func (c *CatalogStore) GetHead(ctx context.Context, scope ScopeRef) (*HeadRecord, error) {
	q := `SELECT revision, updated_at FROM workspace_scope_heads WHERE scope_kind = ` + c.ph(1) + ` AND agent_id = ` + c.ph(2) +
		` AND project_id = ` + c.ph(3) + ` AND session_id = ` + c.ph(4)
	var rec HeadRecord
	rec.ScopeRef = scope
	err := c.db.QueryRowContext(ctx, q, string(scope.Kind), scope.AgentID, scope.ProjectID, scope.SessionID).Scan(&rec.Revision, &rec.UpdatedAt)
	if err == sql.ErrNoRows {
		return &HeadRecord{ScopeRef: scope}, nil
	}
	if err != nil {
		return nil, err
	}
	return &rec, nil
}

func (c *CatalogStore) EnsureHead(ctx context.Context, tx *sql.Tx, scope ScopeRef) error {
	now := nowUTC()
	if c.dialect == "postgres" {
		_, err := tx.ExecContext(ctx,
			`INSERT INTO workspace_scope_heads (scope_kind, agent_id, project_id, session_id, revision, updated_at)
			 VALUES ($1, $2, $3, $4, 0, $5)
			 ON CONFLICT (scope_kind, agent_id, project_id, session_id) DO NOTHING`,
			string(scope.Kind), scope.AgentID, scope.ProjectID, scope.SessionID, now)
		return err
	}
	_, err := tx.ExecContext(ctx,
		`INSERT OR IGNORE INTO workspace_scope_heads (scope_kind, agent_id, project_id, session_id, revision, updated_at)
		 VALUES (?, ?, ?, ?, 0, ?)`,
		string(scope.Kind), scope.AgentID, scope.ProjectID, scope.SessionID, now)
	return err
}

func (c *CatalogStore) IncrementHead(ctx context.Context, tx *sql.Tx, scope ScopeRef) (int64, error) {
	if err := c.EnsureHead(ctx, tx, scope); err != nil {
		return 0, err
	}
	now := nowUTC()
	q, args := c.incrementHeadUpdate(scope, now)
	_, err := tx.ExecContext(ctx, q, args...)
	if err != nil {
		return 0, err
	}
	var rev int64
	err = tx.QueryRowContext(ctx,
		`SELECT revision FROM workspace_scope_heads WHERE scope_kind = `+c.ph(1)+` AND agent_id = `+c.ph(2)+` AND project_id = `+c.ph(3)+` AND session_id = `+c.ph(4),
		string(scope.Kind), scope.AgentID, scope.ProjectID, scope.SessionID).Scan(&rev)
	return rev, err
}

func (c *CatalogStore) incrementHeadUpdate(scope ScopeRef, now any) (string, []any) {
	q := `UPDATE workspace_scope_heads SET revision = revision + 1, updated_at = ` + c.ph(5) + `
			 WHERE scope_kind = ` + c.ph(1) + ` AND agent_id = ` + c.ph(2) + ` AND project_id = ` + c.ph(3) + ` AND session_id = ` + c.ph(4)
	args := []any{now, string(scope.Kind), scope.AgentID, scope.ProjectID, scope.SessionID}
	if c.dialect == "postgres" {
		args = []any{string(scope.Kind), scope.AgentID, scope.ProjectID, scope.SessionID, now}
	}
	return q, args
}

func (c *CatalogStore) appendEvent(ctx context.Context, tx *sql.Tx, scope ScopeRef, revision int64, fileID string, eventType EventType) error {
	_, err := tx.ExecContext(ctx,
		`INSERT INTO workspace_scope_events (scope_kind, agent_id, project_id, session_id, revision, file_id, event_type, occurred_at)
		 VALUES (`+c.ph(1)+`, `+c.ph(2)+`, `+c.ph(3)+`, `+c.ph(4)+`, `+c.ph(5)+`, `+c.ph(6)+`, `+c.ph(7)+`, `+c.ph(8)+`)`,
		string(scope.Kind), scope.AgentID, scope.ProjectID, scope.SessionID, revision, fileID, string(eventType), nowUTC())
	return err
}

func (c *CatalogStore) findFileByScopePath(ctx context.Context, tx *sql.Tx, scope ScopeRef, logicalPath string) (*FileRecord, error) {
	return c.findFileByScopePathWithDeleted(ctx, tx, scope, logicalPath, false)
}

func (c *CatalogStore) findAnyFileByScopePath(ctx context.Context, tx *sql.Tx, scope ScopeRef, logicalPath string) (*FileRecord, error) {
	return c.findFileByScopePathWithDeleted(ctx, tx, scope, logicalPath, true)
}

func (c *CatalogStore) findFileByScopePathWithDeleted(ctx context.Context, tx *sql.Tx, scope ScopeRef, logicalPath string, includeDeleted bool) (*FileRecord, error) {
	q := `SELECT f.id, f.agent_id, f.scope_kind, f.project_id, f.session_id, f.logical_path, f.display_name,
			f.current_blob_id, b.size_bytes, b.content_type, b.sha256,
			f.updated_at, f.created_at, f.deleted_at
		FROM workspace_files f
		JOIN workspace_blobs b ON b.id = f.current_blob_id
		WHERE f.agent_id = ` + c.ph(1) + ` AND f.scope_kind = ` + c.ph(2) + `
		  AND f.project_id = ` + c.ph(3) + ` AND f.session_id = ` + c.ph(4) + `
		  AND f.logical_path = ` + c.ph(5)
	if !includeDeleted {
		q += ` AND f.deleted_at IS NULL`
	}
	row := tx.QueryRowContext(ctx, q, scope.AgentID, string(scope.Kind), scope.ProjectID, scope.SessionID, logicalPath)
	return scanFileRecord(row)
}

func (c *CatalogStore) getFileByID(ctx context.Context, fileID string) (*FileRecord, error) {
	q := `SELECT f.id, f.agent_id, f.scope_kind, f.project_id, f.session_id, f.logical_path, f.display_name,
			f.current_blob_id, b.size_bytes, b.content_type, b.sha256,
			f.updated_at, f.created_at, f.deleted_at
		FROM workspace_files f
		JOIN workspace_blobs b ON b.id = f.current_blob_id
		WHERE f.id = ` + c.ph(1)
	row := c.db.QueryRowContext(ctx, q, fileID)
	return scanFileRecord(row)
}

func scanFileRecord(scanner interface{ Scan(dest ...any) error }) (*FileRecord, error) {
	var rec FileRecord
	var scopeKind string
	var deletedAt sql.NullTime
	err := scanner.Scan(
		&rec.ID,
		&rec.AgentID,
		&scopeKind,
		&rec.ProjectID,
		&rec.SessionID,
		&rec.LogicalPath,
		&rec.DisplayName,
		&rec.CurrentBlobID,
		&rec.SizeBytes,
		&rec.ContentType,
		&rec.SHA256,
		&rec.UpdatedAt,
		&rec.CreatedAt,
		&deletedAt,
	)
	if err != nil {
		return nil, err
	}
	rec.ScopeKind = ScopeKind(scopeKind)
	if deletedAt.Valid {
		v := deletedAt.Time
		rec.DeletedAt = &v
	}
	return &rec, nil
}

func (c *CatalogStore) getBlobByID(ctx context.Context, blobID string) (*BlobRecord, error) {
	row := c.db.QueryRowContext(ctx,
		`SELECT id, storage_key, size_bytes, content_type, sha256, etag, backend_version_id, created_at, updated_at
		 FROM workspace_blobs WHERE id = `+c.ph(1), blobID)
	return scanBlobRecord(row)
}

func (c *CatalogStore) getBlobByIDTx(ctx context.Context, tx *sql.Tx, blobID string) (*BlobRecord, error) {
	row := tx.QueryRowContext(ctx,
		`SELECT id, storage_key, size_bytes, content_type, sha256, etag, backend_version_id, created_at, updated_at
		 FROM workspace_blobs WHERE id = `+c.ph(1), blobID)
	return scanBlobRecord(row)
}

func scanBlobRecord(scanner interface{ Scan(dest ...any) error }) (*BlobRecord, error) {
	var rec BlobRecord
	err := scanner.Scan(
		&rec.ID,
		&rec.StorageKey,
		&rec.SizeBytes,
		&rec.ContentType,
		&rec.SHA256,
		&rec.ETag,
		&rec.BackendVersionID,
		&rec.CreatedAt,
		&rec.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &rec, nil
}

func (c *CatalogStore) listFilesForView(ctx context.Context, view ViewRef) ([]FileRecord, error) {
	var (
		q    string
		args []any
	)
	switch view.Kind {
	case ViewKindProjectTree:
		q = `SELECT f.id, f.agent_id, f.scope_kind, f.project_id, f.session_id, f.logical_path, f.display_name,
				f.current_blob_id, b.size_bytes, b.content_type, b.sha256,
				f.updated_at, f.created_at, f.deleted_at
			FROM workspace_files f
			JOIN workspace_blobs b ON b.id = f.current_blob_id
			WHERE f.agent_id = ` + c.ph(1) + ` AND f.project_id = ` + c.ph(2) + `
			  AND f.deleted_at IS NULL
			  AND (
			    f.scope_kind = ` + c.ph(3) + `
			    OR (f.scope_kind = ` + c.ph(4) + ` AND (` + c.ph(5) + ` = '' OR f.session_id = ` + c.ph(5) + `))
			  )
			ORDER BY f.scope_kind, f.logical_path`
		args = c.projectTreeListArgs(view)
	case ViewKindSession:
		q = `SELECT f.id, f.agent_id, f.scope_kind, f.project_id, f.session_id, f.logical_path, f.display_name,
				f.current_blob_id, b.size_bytes, b.content_type, b.sha256,
				f.updated_at, f.created_at, f.deleted_at
			FROM workspace_files f
			JOIN workspace_blobs b ON b.id = f.current_blob_id
			WHERE f.agent_id = ` + c.ph(1) + ` AND f.session_id = ` + c.ph(2) + `
			  AND f.scope_kind = ` + c.ph(3) + ` AND f.deleted_at IS NULL
			ORDER BY f.logical_path`
		args = []any{view.AgentID, view.SessionID, string(ScopeKindSession)}
	default:
		q = `SELECT f.id, f.agent_id, f.scope_kind, f.project_id, f.session_id, f.logical_path, f.display_name,
				f.current_blob_id, b.size_bytes, b.content_type, b.sha256,
				f.updated_at, f.created_at, f.deleted_at
			FROM workspace_files f
			JOIN workspace_blobs b ON b.id = f.current_blob_id
			WHERE f.agent_id = ` + c.ph(1) + ` AND f.deleted_at IS NULL
			ORDER BY f.project_id, f.session_id, f.logical_path`
		args = []any{view.AgentID}
	}
	rows, err := c.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FileRecord
	for rows.Next() {
		rec, err := scanFileRecord(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *rec)
	}
	return out, rows.Err()
}

func (c *CatalogStore) projectTreeListArgs(view ViewRef) []any {
	args := []any{view.AgentID, view.ProjectID, string(ScopeKindProjectRoot), string(ScopeKindProjectSession), view.SessionID}
	if c.dialect != "postgres" {
		args = append(args, view.SessionID)
	}
	return args
}

func (c *CatalogStore) listEvents(ctx context.Context, scope ScopeRef, since int64) ([]ScopeEventRecord, error) {
	rows, err := c.db.QueryContext(ctx,
		`SELECT scope_kind, agent_id, project_id, session_id, revision, file_id, event_type, occurred_at
		 FROM workspace_scope_events
		 WHERE scope_kind = `+c.ph(1)+` AND agent_id = `+c.ph(2)+` AND project_id = `+c.ph(3)+`
		   AND session_id = `+c.ph(4)+` AND revision > `+c.ph(5)+`
		 ORDER BY revision ASC`,
		string(scope.Kind), scope.AgentID, scope.ProjectID, scope.SessionID, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ScopeEventRecord
	for rows.Next() {
		var rec ScopeEventRecord
		var scopeKind string
		var eventType string
		if err := rows.Scan(&scopeKind, &rec.AgentID, &rec.ProjectID, &rec.SessionID, &rec.Revision, &rec.FileID, &eventType, &rec.OccurredAt); err != nil {
			return nil, err
		}
		rec.ScopeRef = ScopeRef{Kind: ScopeKind(scopeKind), AgentID: rec.AgentID, ProjectID: rec.ProjectID, SessionID: rec.SessionID}
		rec.EventType = EventType(eventType)
		out = append(out, rec)
	}
	return out, rows.Err()
}

func (c *CatalogStore) upsertSnapshot(ctx context.Context, view ViewRef, revision int64, storageKey string, size int64) error {
	now := nowUTC()
	if c.dialect == "postgres" {
		_, err := c.db.ExecContext(ctx,
			`INSERT INTO workspace_snapshots (view_kind, agent_id, project_id, session_id, revision, storage_key, size_bytes, created_at)
			 VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
			 ON CONFLICT (view_kind, agent_id, project_id, session_id, revision)
			 DO UPDATE SET storage_key = EXCLUDED.storage_key, size_bytes = EXCLUDED.size_bytes`,
			string(view.Kind), view.AgentID, view.ProjectID, view.SessionID, revision, storageKey, size, now)
		return err
	}
	_, err := c.db.ExecContext(ctx,
		`INSERT OR REPLACE INTO workspace_snapshots (view_kind, agent_id, project_id, session_id, revision, storage_key, size_bytes, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		string(view.Kind), view.AgentID, view.ProjectID, view.SessionID, revision, storageKey, size, now)
	return err
}

func (c *CatalogStore) latestSnapshot(ctx context.Context, view ViewRef) (*SnapshotRecord, error) {
	row := c.db.QueryRowContext(ctx,
		`SELECT view_kind, agent_id, project_id, session_id, revision, storage_key, size_bytes, created_at
		 FROM workspace_snapshots
		 WHERE view_kind = `+c.ph(1)+` AND agent_id = `+c.ph(2)+` AND project_id = `+c.ph(3)+` AND session_id = `+c.ph(4)+`
		 ORDER BY revision DESC LIMIT 1`,
		string(view.Kind), view.AgentID, view.ProjectID, view.SessionID)
	var rec SnapshotRecord
	var viewKind string
	err := row.Scan(&viewKind, &rec.AgentID, &rec.ProjectID, &rec.SessionID, &rec.Revision, &rec.StorageKey, &rec.SizeBytes, &rec.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	rec.Kind = ViewKind(viewKind)
	rec.ViewRef = view
	return &rec, nil
}

func (c *CatalogStore) listSnapshots(ctx context.Context, view ViewRef) ([]SnapshotRecord, error) {
	rows, err := c.db.QueryContext(ctx,
		`SELECT view_kind, agent_id, project_id, session_id, revision, storage_key, size_bytes, created_at
		 FROM workspace_snapshots
		 WHERE view_kind = `+c.ph(1)+` AND agent_id = `+c.ph(2)+` AND project_id = `+c.ph(3)+` AND session_id = `+c.ph(4)+`
		 ORDER BY revision DESC`,
		string(view.Kind), view.AgentID, view.ProjectID, view.SessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SnapshotRecord
	for rows.Next() {
		var rec SnapshotRecord
		var viewKind string
		if err := rows.Scan(&viewKind, &rec.AgentID, &rec.ProjectID, &rec.SessionID, &rec.Revision, &rec.StorageKey, &rec.SizeBytes, &rec.CreatedAt); err != nil {
			return nil, err
		}
		rec.Kind = ViewKind(viewKind)
		rec.ViewRef = view
		out = append(out, rec)
	}
	return out, rows.Err()
}

func (c *CatalogStore) deleteSnapshot(ctx context.Context, view ViewRef, revision int64) error {
	_, err := c.db.ExecContext(ctx,
		`DELETE FROM workspace_snapshots
		 WHERE view_kind = `+c.ph(1)+` AND agent_id = `+c.ph(2)+` AND project_id = `+c.ph(3)+` AND session_id = `+c.ph(4)+` AND revision = `+c.ph(5),
		string(view.Kind), view.AgentID, view.ProjectID, view.SessionID, revision)
	return err
}

func nextID(prefix string) string {
	return prefix + "_" + uuid.NewString()
}
