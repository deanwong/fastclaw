package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

const WorkspaceQuotaSettingsName = "workspace.quota"

func (d *DBStore) GetWorkspaceFSQuotaSettings(ctx context.Context) (WorkspaceFSQuotaSettings, error) {
	rec, err := d.GetConfigByName(ctx, KindSetting, "", "", WorkspaceQuotaSettingsName)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return WorkspaceFSQuotaSettings{EnforcementMode: WorkspaceFSQuotaModeOff}, nil
		}
		return WorkspaceFSQuotaSettings{}, err
	}
	if rec == nil || rec.Data == nil {
		return WorkspaceFSQuotaSettings{EnforcementMode: WorkspaceFSQuotaModeOff}, nil
	}
	hardLimitBytes := int64(0)
	switch v := rec.Data["hardLimitBytes"].(type) {
	case int64:
		hardLimitBytes = v
	case float64:
		hardLimitBytes = int64(v)
	}
	mode, _ := rec.Data["enforcementMode"].(string)
	return WorkspaceFSQuotaSettings{
		HardLimitBytes:  hardLimitBytes,
		EnforcementMode: normalizeWorkspaceFSQuotaMode(mode),
	}, nil
}

func (d *DBStore) GetWorkspaceFSUserQuota(ctx context.Context, userID string) (*WorkspaceFSUserQuota, error) {
	row := d.db.QueryRowContext(ctx,
		fmt.Sprintf(`SELECT user_id, has_override, hard_limit_bytes, enforcement_mode, state,
				last_evaluated_bytes, last_evaluated_at, blocked_at, blocked_reason, updated_at, updated_by
			FROM workspace_fs_quota_user WHERE user_id = %s`, d.ph(1)), userID)
	q, err := scanWorkspaceFSUserQuota(row)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return defaultWorkspaceFSUserQuota(userID), nil
		}
		return nil, scanErr(err)
	}
	return q, nil
}

func (d *DBStore) SetWorkspaceFSUserQuota(ctx context.Context, quota *WorkspaceFSUserQuota) error {
	if quota == nil || quota.UserID == "" {
		return errors.New("store: SetWorkspaceFSUserQuota requires user_id")
	}
	if quota.HardLimitBytes < 0 {
		return errors.New("store: hard_limit_bytes must be >= 0")
	}
	mode := normalizeWorkspaceFSQuotaMode(quota.EnforcementMode)
	hasOverride := quota.HasOverride
	if !hasOverride && (quota.HardLimitBytes > 0 || mode != WorkspaceFSQuotaModeOff) {
		hasOverride = true
	}
	now := time.Now().UTC()
	if d.dialect == "postgres" {
		if _, err := d.db.ExecContext(ctx,
			`INSERT INTO workspace_fs_quota_user
				(user_id, soft_limit_bytes, hard_limit_bytes, enforcement_mode, has_override, updated_at, updated_by)
				 VALUES ($1, 0, $2, $3, $4, $5, $6)
				 ON CONFLICT (user_id) DO UPDATE SET
					hard_limit_bytes=$2, enforcement_mode=$3, has_override=$4, updated_at=$5, updated_by=$6`,
			quota.UserID, quota.HardLimitBytes, mode, hasOverride, now, quota.UpdatedBy); err != nil {
			return err
		}
		_, err := d.EvaluateWorkspaceFSUserQuota(ctx, quota.UserID)
		return err
	}
	if _, err := d.db.ExecContext(ctx,
		`INSERT INTO workspace_fs_quota_user
			(user_id, soft_limit_bytes, hard_limit_bytes, enforcement_mode, has_override, updated_at, updated_by)
		 VALUES (?, 0, ?, ?, ?, ?, ?)
		 ON CONFLICT (user_id) DO UPDATE SET
			hard_limit_bytes=excluded.hard_limit_bytes,
			enforcement_mode=excluded.enforcement_mode,
			has_override=excluded.has_override,
			updated_at=excluded.updated_at,
			updated_by=excluded.updated_by`,
		quota.UserID, quota.HardLimitBytes, mode, boolToInt(hasOverride), now, quota.UpdatedBy); err != nil {
		return err
	}
	_, err := d.EvaluateWorkspaceFSUserQuota(ctx, quota.UserID)
	return err
}

func (d *DBStore) EvaluateWorkspaceFSUserQuota(ctx context.Context, userID string) (*WorkspaceFSUserQuota, error) {
	if userID == "" {
		return nil, errors.New("store: EvaluateWorkspaceFSUserQuota requires user_id")
	}
	quota, err := d.GetWorkspaceFSUserQuota(ctx, userID)
	if err != nil {
		return nil, err
	}
	settings, err := d.GetWorkspaceFSQuotaSettings(ctx)
	if err != nil {
		return nil, err
	}
	var usage int64
	if err := d.db.QueryRowContext(ctx,
		fmt.Sprintf(`SELECT COALESCE(SUM(hot_size_bytes), 0)
			FROM workspace_fs_usage_session WHERE user_id = %s`, d.ph(1)), userID).Scan(&usage); err != nil {
		return nil, err
	}
	effective := EffectiveWorkspaceFSQuota(settings, quota)
	state, reason := WorkspaceFSQuotaEvaluationState(effective.HardLimitBytes, effective.EnforcementMode, usage)
	if err := d.SetWorkspaceFSUserQuotaState(ctx, userID, state, usage, reason); err != nil {
		return nil, err
	}
	return d.GetWorkspaceFSUserQuota(ctx, userID)
}

func (d *DBStore) SetWorkspaceFSUserQuotaState(ctx context.Context, userID, state string, evaluatedBytes int64, reason string) error {
	if userID == "" {
		return errors.New("store: SetWorkspaceFSUserQuotaState requires user_id")
	}
	if evaluatedBytes < 0 {
		evaluatedBytes = 0
	}
	state = normalizeWorkspaceFSQuotaState(state)
	now := time.Now().UTC()
	var blockedAt any
	if state == WorkspaceFSQuotaStateBlocked {
		blockedAt = now
	}
	if d.dialect == "postgres" {
		_, err := d.db.ExecContext(ctx,
			`INSERT INTO workspace_fs_quota_user
				(user_id, soft_limit_bytes, has_override, state, last_evaluated_bytes, last_evaluated_at, blocked_at, blocked_reason, updated_at)
			 VALUES ($1, 0, FALSE, $2, $3, $4, $5, $6, $7)
			 ON CONFLICT (user_id) DO UPDATE SET
				state=$2, last_evaluated_bytes=$3, last_evaluated_at=$4,
				blocked_at=$5, blocked_reason=$6, updated_at=$7`,
			userID, state, evaluatedBytes, now, blockedAt, reason, now)
		return err
	}
	_, err := d.db.ExecContext(ctx,
		`INSERT INTO workspace_fs_quota_user
			(user_id, soft_limit_bytes, has_override, state, last_evaluated_bytes, last_evaluated_at, blocked_at, blocked_reason, updated_at)
		 VALUES (?, 0, 0, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT (user_id) DO UPDATE SET
			state=excluded.state,
			last_evaluated_bytes=excluded.last_evaluated_bytes,
			last_evaluated_at=excluded.last_evaluated_at,
			blocked_at=excluded.blocked_at,
			blocked_reason=excluded.blocked_reason,
			updated_at=excluded.updated_at`,
		userID, state, evaluatedBytes, now, blockedAt, reason, now)
	return err
}

func WorkspaceFSQuotaEvaluationState(hardLimitBytes int64, enforcementMode string, usageBytes int64) (string, string) {
	mode := normalizeWorkspaceFSQuotaMode(enforcementMode)
	if mode == WorkspaceFSQuotaModeOff {
		return WorkspaceFSQuotaStateOK, ""
	}
	if hardLimitBytes > 0 && usageBytes >= hardLimitBytes {
		reason := fmt.Sprintf("workspace usage %d bytes exceeds hard limit %d bytes", usageBytes, hardLimitBytes)
		if mode == WorkspaceFSQuotaModeBlock {
			return WorkspaceFSQuotaStateBlocked, reason
		}
		return WorkspaceFSQuotaStateOverHard, reason
	}
	return WorkspaceFSQuotaStateOK, ""
}

func defaultWorkspaceFSUserQuota(userID string) *WorkspaceFSUserQuota {
	return &WorkspaceFSUserQuota{
		UserID:          userID,
		HasOverride:     false,
		EnforcementMode: WorkspaceFSQuotaModeOff,
		State:           WorkspaceFSQuotaStateOK,
	}
}

func scanWorkspaceFSUserQuota(row interface{ Scan(dest ...any) error }) (*WorkspaceFSUserQuota, error) {
	var q WorkspaceFSUserQuota
	var lastEvaluatedAt, blockedAt sql.NullTime
	if err := row.Scan(
		&q.UserID,
		&q.HasOverride,
		&q.HardLimitBytes,
		&q.EnforcementMode,
		&q.State,
		&q.LastEvaluatedBytes,
		&lastEvaluatedAt,
		&blockedAt,
		&q.BlockedReason,
		&q.UpdatedAt,
		&q.UpdatedBy,
	); err != nil {
		return nil, scanErr(err)
	}
	q.EnforcementMode = normalizeWorkspaceFSQuotaMode(q.EnforcementMode)
	q.State = normalizeWorkspaceFSQuotaState(q.State)
	if lastEvaluatedAt.Valid {
		t := lastEvaluatedAt.Time
		q.LastEvaluatedAt = &t
	}
	if blockedAt.Valid {
		t := blockedAt.Time
		q.BlockedAt = &t
	}
	return &q, nil
}

func normalizeWorkspaceFSQuotaMode(mode string) string {
	switch mode {
	case WorkspaceFSQuotaModeMonitor, WorkspaceFSQuotaModeBlock:
		return mode
	default:
		return WorkspaceFSQuotaModeOff
	}
}

func normalizeWorkspaceFSQuotaState(state string) string {
	switch state {
	case WorkspaceFSQuotaStateOverHard, WorkspaceFSQuotaStateBlocked:
		return state
	default:
		return WorkspaceFSQuotaStateOK
	}
}
