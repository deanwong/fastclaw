package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

func (d *DBStore) ListWorkspaceFSUsageCandidates(ctx context.Context, staleBefore time.Time, limit int) ([]WorkspaceFSSessionCandidate, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := d.db.QueryContext(ctx,
		fmt.Sprintf(`SELECT s.user_id, s.agent_id, s.session_key, s.project_id, s.updated_at
			FROM sessions s
			LEFT JOIN workspace_fs_usage_session u
			  ON u.user_id = s.user_id AND u.agent_id = s.agent_id AND u.session_id = s.session_key
			WHERE s.user_id <> '' AND s.agent_id <> '' AND s.session_key <> ''
			  AND (u.scanned_at IS NULL OR u.scanned_at < %s)
			ORDER BY s.updated_at DESC
			LIMIT %d`, d.ph(1), limit),
		staleBefore)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WorkspaceFSSessionCandidate
	for rows.Next() {
		var c WorkspaceFSSessionCandidate
		if err := rows.Scan(&c.UserID, &c.AgentID, &c.SessionID, &c.ProjectID, &c.LastActiveAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (d *DBStore) UpsertWorkspaceFSSessionUsage(ctx context.Context, rec *WorkspaceFSSessionUsage) error {
	if rec == nil {
		return errors.New("store: UpsertWorkspaceFSSessionUsage requires record")
	}
	if rec.UserID == "" || rec.AgentID == "" || rec.SessionID == "" {
		return errors.New("store: UpsertWorkspaceFSSessionUsage requires user_id, agent_id, session_id")
	}
	if rec.State == "" {
		rec.State = WorkspaceFSUsageHot
	}
	now := time.Now().UTC()
	if rec.ScannedAt.IsZero() {
		rec.ScannedAt = now
	}
	if rec.LastSeenAt.IsZero() {
		rec.LastSeenAt = now
	}
	if d.dialect == "postgres" {
		_, err := d.db.ExecContext(ctx,
			`INSERT INTO workspace_fs_usage_session
				(user_id, agent_id, session_id, project_id, state, hot_size_bytes, file_count, dir_count,
				 scanned_at, last_seen_at, error_message, updated_at)
			 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
			 ON CONFLICT (user_id, agent_id, session_id) DO UPDATE SET
				project_id=$4, state=$5, hot_size_bytes=$6, file_count=$7, dir_count=$8,
				scanned_at=$9, last_seen_at=$10, error_message=$11, updated_at=$12`,
			rec.UserID, rec.AgentID, rec.SessionID, rec.ProjectID, rec.State, rec.HotSizeBytes, rec.FileCount, rec.DirCount,
			rec.ScannedAt, rec.LastSeenAt, rec.ErrorMessage, now)
		return err
	}
	_, err := d.db.ExecContext(ctx,
		`INSERT INTO workspace_fs_usage_session
			(user_id, agent_id, session_id, project_id, state, hot_size_bytes, file_count, dir_count,
			 scanned_at, last_seen_at, error_message, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT (user_id, agent_id, session_id) DO UPDATE SET
			project_id=excluded.project_id, state=excluded.state,
			hot_size_bytes=excluded.hot_size_bytes, file_count=excluded.file_count, dir_count=excluded.dir_count,
			scanned_at=excluded.scanned_at, last_seen_at=excluded.last_seen_at,
			error_message=excluded.error_message, updated_at=excluded.updated_at`,
		rec.UserID, rec.AgentID, rec.SessionID, rec.ProjectID, rec.State, rec.HotSizeBytes, rec.FileCount, rec.DirCount,
		rec.ScannedAt, rec.LastSeenAt, rec.ErrorMessage, now)
	return err
}

func (d *DBStore) GetWorkspaceFSUsageTotals(ctx context.Context) (WorkspaceFSUsageTotals, error) {
	row := d.db.QueryRowContext(ctx, `SELECT
		COALESCE(SUM(hot_size_bytes), 0), COALESCE(SUM(file_count), 0), COALESCE(SUM(dir_count), 0),
		COUNT(*), MAX(scanned_at)
		FROM workspace_fs_usage_session`)
	var out WorkspaceFSUsageTotals
	var scanned any
	if err := row.Scan(&out.HotSizeBytes, &out.FileCount, &out.DirCount, &out.SessionCount, &scanned); err != nil {
		return WorkspaceFSUsageTotals{}, err
	}
	out.ScannedAt = workspaceFSTimeFromDB(scanned)
	return out, nil
}

func (d *DBStore) GetWorkspaceFSUserUsage(ctx context.Context, userID string) (WorkspaceFSUsageRank, error) {
	rows, err := d.db.QueryContext(ctx,
		fmt.Sprintf(`SELECT u.user_id,
				COALESCE(SUM(u.hot_size_bytes), 0), COALESCE(SUM(u.file_count), 0), COALESCE(SUM(u.dir_count), 0),
				COUNT(*), MAX(u.scanned_at), COALESCE(q.soft_limit_bytes, -1),
				COALESCE(q.hard_limit_bytes, 0), COALESCE(q.enforcement_mode, ''), COALESCE(q.state, ''),
				COALESCE(q.last_evaluated_bytes, 0)
			FROM workspace_fs_usage_session u
			LEFT JOIN workspace_fs_quota_user q ON q.user_id = u.user_id
			WHERE u.user_id = %s
			GROUP BY u.user_id, q.soft_limit_bytes, q.hard_limit_bytes, q.enforcement_mode, q.state, q.last_evaluated_bytes`, d.ph(1)), userID)
	if err != nil {
		return WorkspaceFSUsageRank{}, err
	}
	defer rows.Close()
	if rows.Next() {
		return scanWorkspaceFSUsageRank(rows, true)
	}
	return WorkspaceFSUsageRank{}, sql.ErrNoRows
}

func (d *DBStore) ListWorkspaceFSUserUsage(ctx context.Context, opts PagingOptions) ([]WorkspaceFSUsageRank, error) {
	paging := normalizePaging(opts, 20)
	rows, err := d.db.QueryContext(ctx,
		fmt.Sprintf(`SELECT u.user_id,
				COALESCE(SUM(u.hot_size_bytes), 0), COALESCE(SUM(u.file_count), 0), COALESCE(SUM(u.dir_count), 0),
				COUNT(*), MAX(u.scanned_at), COALESCE(q.soft_limit_bytes, -1),
				COALESCE(q.hard_limit_bytes, 0), COALESCE(q.enforcement_mode, ''), COALESCE(q.state, ''),
				COALESCE(q.last_evaluated_bytes, 0)
			FROM workspace_fs_usage_session u
			LEFT JOIN workspace_fs_quota_user q ON q.user_id = u.user_id
			GROUP BY u.user_id, q.soft_limit_bytes, q.hard_limit_bytes, q.enforcement_mode, q.state, q.last_evaluated_bytes
			ORDER BY COALESCE(SUM(u.hot_size_bytes), 0) DESC
			LIMIT %s OFFSET %s`, d.ph(1), d.ph(2)), paging.Limit, paging.Offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WorkspaceFSUsageRank
	for rows.Next() {
		rank, err := scanWorkspaceFSUsageRank(rows, true)
		if err != nil {
			return nil, err
		}
		out = append(out, rank)
	}
	return out, rows.Err()
}

func (d *DBStore) ListWorkspaceFSAgentUsage(ctx context.Context, opts PagingOptions) ([]WorkspaceFSUsageRank, error) {
	paging := normalizePaging(opts, 20)
	rows, err := d.db.QueryContext(ctx,
		fmt.Sprintf(`SELECT agent_id,
				COALESCE(SUM(hot_size_bytes), 0), COALESCE(SUM(file_count), 0), COALESCE(SUM(dir_count), 0),
				COUNT(*), MAX(scanned_at)
			FROM workspace_fs_usage_session
			GROUP BY agent_id
			ORDER BY COALESCE(SUM(hot_size_bytes), 0) DESC
			LIMIT %s OFFSET %s`, d.ph(1), d.ph(2)), paging.Limit, paging.Offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WorkspaceFSUsageRank
	for rows.Next() {
		rank, err := scanWorkspaceFSUsageRank(rows, false)
		if err != nil {
			return nil, err
		}
		out = append(out, rank)
	}
	return out, rows.Err()
}

func (d *DBStore) ListWorkspaceFSSessionUsage(ctx context.Context, q WorkspaceFSSessionUsageQuery) ([]WorkspaceFSSessionUsage, error) {
	paging := normalizePaging(PagingOptions{Limit: q.Limit, Offset: q.Offset}, 50)
	where := "WHERE 1=1"
	args := []any{}
	if q.UserID != "" {
		args = append(args, q.UserID)
		where += fmt.Sprintf(" AND u.user_id = %s", d.ph(len(args)))
	}
	if q.AgentID != "" {
		args = append(args, q.AgentID)
		where += fmt.Sprintf(" AND u.agent_id = %s", d.ph(len(args)))
	}
	args = append(args, paging.Limit, paging.Offset)
	rows, err := d.db.QueryContext(ctx,
		fmt.Sprintf(`SELECT u.user_id, u.agent_id, u.session_id, u.project_id, u.state, u.hot_size_bytes,
				u.file_count, u.dir_count, u.scanned_at, u.last_seen_at, u.error_message, u.updated_at,
				COALESCE(q.soft_limit_bytes, -1)
			FROM workspace_fs_usage_session u
			LEFT JOIN workspace_fs_quota_user q ON q.user_id = u.user_id
			%s
			ORDER BY u.hot_size_bytes DESC, u.scanned_at DESC
			LIMIT %s OFFSET %s`, where, d.ph(len(args)-1), d.ph(len(args))), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WorkspaceFSSessionUsage
	for rows.Next() {
		rec, err := scanWorkspaceFSSessionUsage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}
