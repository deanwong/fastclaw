package workspace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
)

type CatalogToStoreMigrationOptions struct {
	DryRun    bool
	Overwrite bool
}

type CatalogToStoreMigrationReport struct {
	Scanned   int
	Copied    int
	Skipped   int
	Conflicts int
	Failed    int
	Bytes     int64
}

func MigrateCatalogToStore(
	ctx context.Context,
	source *FileService,
	target Store,
	opts CatalogToStoreMigrationOptions,
) (CatalogToStoreMigrationReport, error) {
	var report CatalogToStoreMigrationReport
	if source == nil {
		return report, errors.New("workspace migration: source catalog service is required")
	}
	if target == nil && !opts.DryRun {
		return report, errors.New("workspace migration: target store is required")
	}
	files, err := source.catalog.listActiveFiles(ctx)
	if err != nil {
		return report, err
	}
	for _, file := range files {
		report.Scanned++
		if err := migrateCatalogFile(ctx, source, target, file, opts, &report); err != nil {
			report.Failed++
			return report, err
		}
	}
	return report, nil
}

func migrateCatalogFile(
	ctx context.Context,
	source *FileService,
	target Store,
	file FileRecord,
	opts CatalogToStoreMigrationOptions,
	report *CatalogToStoreMigrationReport,
) error {
	projectID, sessionID, logicalPath, err := migrationTargetPath(file)
	if err != nil {
		return err
	}
	if opts.DryRun {
		report.Skipped++
		report.Bytes += file.SizeBytes
		return nil
	}
	if !opts.Overwrite {
		same, exists, err := targetHasSameFile(ctx, target, file, projectID, sessionID, logicalPath)
		if err != nil {
			return err
		}
		if exists && same {
			report.Skipped++
			return nil
		}
		if exists {
			report.Conflicts++
			return fmt.Errorf("workspace migration conflict: %s/%s already exists with different content", file.AgentID, logicalPath)
		}
	}
	_, rc, err := source.OpenFile(ctx, file.ID)
	if err != nil {
		return fmt.Errorf("open catalog file %s: %w", file.ID, err)
	}
	defer rc.Close()
	if err := target.Put(ctx, file.AgentID, projectID, sessionID, logicalPath, rc, file.SizeBytes, file.ContentType); err != nil {
		return fmt.Errorf("copy catalog file %s to target: %w", file.ID, err)
	}
	report.Copied++
	report.Bytes += file.SizeBytes
	return nil
}

func migrationTargetPath(file FileRecord) (projectID, sessionID, logicalPath string, err error) {
	if file.LogicalPath == "" {
		return "", "", "", fmt.Errorf("workspace migration: file %s has empty logical path", file.ID)
	}
	switch file.ScopeKind {
	case ScopeKindAgentRoot:
		return "", "", file.LogicalPath, nil
	case ScopeKindSession:
		return "", file.SessionID, file.LogicalPath, nil
	case ScopeKindProjectRoot:
		return file.ProjectID, "", file.LogicalPath, nil
	case ScopeKindProjectSession:
		return file.ProjectID, file.SessionID, file.LogicalPath, nil
	default:
		return "", "", "", fmt.Errorf("workspace migration: unsupported scope kind %q for file %s", file.ScopeKind, file.ID)
	}
}

func targetHasSameFile(
	ctx context.Context,
	target Store,
	file FileRecord,
	projectID, sessionID, logicalPath string,
) (same bool, exists bool, err error) {
	targetPath := migrationExactStorePath(file, logicalPath)
	infos, err := target.List(ctx, file.AgentID, projectID, sessionID)
	if err != nil {
		return false, false, fmt.Errorf("list target scope for %s/%s: %w", file.AgentID, logicalPath, err)
	}
	found := false
	for _, info := range infos {
		if info.Path == targetPath {
			found = true
			break
		}
	}
	if !found {
		return false, false, nil
	}
	rc, err := target.Get(ctx, file.AgentID, projectID, sessionID, targetPath)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return false, false, nil
		}
		return false, false, fmt.Errorf("read target file %s/%s: %w", file.AgentID, targetPath, err)
	}
	defer rc.Close()
	hash, err := readerSHA256(rc)
	if err != nil {
		return false, true, fmt.Errorf("hash target file %s/%s: %w", file.AgentID, targetPath, err)
	}
	return hash == file.SHA256, true, nil
}

func migrationExactStorePath(file FileRecord, logicalPath string) string {
	if file.ScopeKind == ScopeKindProjectSession {
		return file.SessionID + "/" + logicalPath
	}
	return logicalPath
}

func readerSHA256(r io.Reader) (string, error) {
	h := sha256.New()
	if _, err := io.Copy(h, r); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (c *CatalogStore) listActiveFiles(ctx context.Context) ([]FileRecord, error) {
	rows, err := c.db.QueryContext(ctx,
		`SELECT f.id, f.agent_id, f.scope_kind, f.project_id, f.session_id, f.logical_path, f.display_name,
			f.current_blob_id, b.size_bytes, b.content_type, b.sha256,
			f.updated_at, f.created_at, f.deleted_at
		FROM workspace_files f
		JOIN workspace_blobs b ON b.id = f.current_blob_id
		WHERE f.deleted_at IS NULL
		ORDER BY f.agent_id, f.project_id, f.session_id, f.logical_path`)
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
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
