package store

import (
	"context"
	"errors"
	"fmt"
	"time"
)

func (d *DBStore) GetWorkspaceFSUserQuota(ctx context.Context, userID string) (*WorkspaceFSUserQuota, error) {
	row := d.db.QueryRowContext(ctx,
		fmt.Sprintf(`SELECT user_id, soft_limit_bytes, updated_at, updated_by
			FROM workspace_fs_quota_user WHERE user_id = %s`, d.ph(1)), userID)
	var q WorkspaceFSUserQuota
	if err := row.Scan(&q.UserID, &q.SoftLimitBytes, &q.UpdatedAt, &q.UpdatedBy); err != nil {
		return nil, scanErr(err)
	}
	return &q, nil
}

func (d *DBStore) SetWorkspaceFSUserQuota(ctx context.Context, quota *WorkspaceFSUserQuota) error {
	if quota == nil || quota.UserID == "" {
		return errors.New("store: SetWorkspaceFSUserQuota requires user_id")
	}
	if quota.SoftLimitBytes < 0 {
		return errors.New("store: soft_limit_bytes must be >= 0")
	}
	now := time.Now().UTC()
	if d.dialect == "postgres" {
		_, err := d.db.ExecContext(ctx,
			`INSERT INTO workspace_fs_quota_user (user_id, soft_limit_bytes, updated_at, updated_by)
			 VALUES ($1, $2, $3, $4)
			 ON CONFLICT (user_id) DO UPDATE SET
				soft_limit_bytes=$2, updated_at=$3, updated_by=$4`,
			quota.UserID, quota.SoftLimitBytes, now, quota.UpdatedBy)
		return err
	}
	_, err := d.db.ExecContext(ctx,
		`INSERT INTO workspace_fs_quota_user (user_id, soft_limit_bytes, updated_at, updated_by)
		 VALUES (?, ?, ?, ?)
		 ON CONFLICT (user_id) DO UPDATE SET
			soft_limit_bytes=excluded.soft_limit_bytes,
			updated_at=excluded.updated_at,
			updated_by=excluded.updated_by`,
		quota.UserID, quota.SoftLimitBytes, now, quota.UpdatedBy)
	return err
}
