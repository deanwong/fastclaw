package store

import (
	"context"
	"database/sql"
	"time"
)

// SessionTurnLeaseStore tracks the currently active top-level turn for a
// (user, agent, session) tuple.
type SessionTurnLeaseStore interface {
	AcquireSessionTurnLease(ctx context.Context, userID, agentID, sessionKey, turnID, holderID string, ttl time.Duration) (bool, error)
	RenewSessionTurnLease(ctx context.Context, userID, agentID, sessionKey, turnID, holderID string, ttl time.Duration) (*SessionTurnLeaseRecord, error)
	GetSessionTurnLease(ctx context.Context, userID, agentID, sessionKey string) (*SessionTurnLeaseRecord, error)
	RequestSessionTurnStop(ctx context.Context, userID, agentID, sessionKey, turnID, reason string) (*SessionTurnLeaseRecord, error)
	ReleaseSessionTurnLease(ctx context.Context, userID, agentID, sessionKey, turnID, holderID string) error
}

type SessionTurnLeaseRecord struct {
	UserID        string
	AgentID       string
	SessionKey    string
	TurnID        string
	HolderID      string
	Status        string
	StopRequested bool
	StopReason    string
	StartedAt     time.Time
	UpdatedAt     time.Time
	ExpiresAt     time.Time
}

func (d *DBStore) AcquireSessionTurnLease(ctx context.Context, userID, agentID, sessionKey, turnID, holderID string, ttl time.Duration) (bool, error) {
	now := time.Now().UTC()
	expires := now.Add(ttl)
	if ttl <= 0 {
		expires = now.Add(2 * time.Hour)
	}
	if d.dialect == "postgres" {
		res, err := d.db.ExecContext(ctx, `
			INSERT INTO session_turn_leases (
				user_id, agent_id, session_key, turn_id, holder_id,
				status, stop_requested, stop_reason, started_at, updated_at, expires_at
			) VALUES ($1, $2, $3, $4, $5, 'active', 0, '', $6, $6, $7)
			ON CONFLICT (user_id, agent_id, session_key) DO UPDATE
			SET turn_id = EXCLUDED.turn_id,
				holder_id = EXCLUDED.holder_id,
				status = 'active',
				stop_requested = 0,
				stop_reason = '',
				started_at = EXCLUDED.started_at,
				updated_at = EXCLUDED.updated_at,
				expires_at = EXCLUDED.expires_at
			WHERE session_turn_leases.expires_at < $6 OR session_turn_leases.holder_id = $5`,
			userID, agentID, sessionKey, turnID, holderID, now, expires)
		if err != nil {
			return false, err
		}
		n, _ := res.RowsAffected()
		return n > 0, nil
	}
	res, err := d.db.ExecContext(ctx, `
		INSERT INTO session_turn_leases (
			user_id, agent_id, session_key, turn_id, holder_id,
			status, stop_requested, stop_reason, started_at, updated_at, expires_at
		) VALUES (?, ?, ?, ?, ?, 'active', 0, '', ?, ?, ?)
		ON CONFLICT (user_id, agent_id, session_key) DO UPDATE
		SET turn_id = excluded.turn_id,
			holder_id = excluded.holder_id,
			status = 'active',
			stop_requested = 0,
			stop_reason = '',
			started_at = excluded.started_at,
			updated_at = excluded.updated_at,
			expires_at = excluded.expires_at
		WHERE session_turn_leases.expires_at < ? OR session_turn_leases.holder_id = ?`,
		userID, agentID, sessionKey, turnID, holderID, now, now, expires, now, holderID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (d *DBStore) RenewSessionTurnLease(ctx context.Context, userID, agentID, sessionKey, turnID, holderID string, ttl time.Duration) (*SessionTurnLeaseRecord, error) {
	now := time.Now().UTC()
	expires := now.Add(ttl)
	if ttl <= 0 {
		expires = now.Add(time.Minute)
	}
	var row *sql.Row
	if d.dialect == "postgres" {
		row = d.db.QueryRowContext(ctx, `
			UPDATE session_turn_leases
			SET updated_at = $6, expires_at = $7
			WHERE user_id = $1 AND agent_id = $2 AND session_key = $3 AND turn_id = $4 AND holder_id = $5
			RETURNING user_id, agent_id, session_key, turn_id, holder_id, status, stop_requested, stop_reason, started_at, updated_at, expires_at`,
			userID, agentID, sessionKey, turnID, holderID, now, expires)
	} else {
		row = d.db.QueryRowContext(ctx, `
			UPDATE session_turn_leases
			SET updated_at = ?, expires_at = ?
			WHERE user_id = ? AND agent_id = ? AND session_key = ? AND turn_id = ? AND holder_id = ?
			RETURNING user_id, agent_id, session_key, turn_id, holder_id, status, stop_requested, stop_reason, started_at, updated_at, expires_at`,
			now, expires, userID, agentID, sessionKey, turnID, holderID)
	}
	return scanSessionTurnLease(row)
}

func (d *DBStore) GetSessionTurnLease(ctx context.Context, userID, agentID, sessionKey string) (*SessionTurnLeaseRecord, error) {
	var row *sql.Row
	if d.dialect == "postgres" {
		row = d.db.QueryRowContext(ctx, `
			SELECT user_id, agent_id, session_key, turn_id, holder_id, status, stop_requested, stop_reason, started_at, updated_at, expires_at
			FROM session_turn_leases
			WHERE user_id = $1 AND agent_id = $2 AND session_key = $3`, userID, agentID, sessionKey)
	} else {
		row = d.db.QueryRowContext(ctx, `
			SELECT user_id, agent_id, session_key, turn_id, holder_id, status, stop_requested, stop_reason, started_at, updated_at, expires_at
			FROM session_turn_leases
			WHERE user_id = ? AND agent_id = ? AND session_key = ?`, userID, agentID, sessionKey)
	}
	return scanSessionTurnLease(row)
}

func (d *DBStore) RequestSessionTurnStop(ctx context.Context, userID, agentID, sessionKey, turnID, reason string) (*SessionTurnLeaseRecord, error) {
	var row *sql.Row
	if d.dialect == "postgres" {
		_, err := d.db.ExecContext(ctx, `
			UPDATE session_turn_leases
			SET status = 'stopping', stop_requested = 1, stop_reason = $4, updated_at = CURRENT_TIMESTAMP
			WHERE user_id = $1 AND agent_id = $2 AND session_key = $3 AND turn_id = $5`,
			userID, agentID, sessionKey, reason, turnID)
		if err != nil {
			return nil, err
		}
		row = d.db.QueryRowContext(ctx, `
			SELECT user_id, agent_id, session_key, turn_id, holder_id, status, stop_requested, stop_reason, started_at, updated_at, expires_at
			FROM session_turn_leases
			WHERE user_id = $1 AND agent_id = $2 AND session_key = $3 AND turn_id = $4`,
			userID, agentID, sessionKey, turnID)
	} else {
		_, err := d.db.ExecContext(ctx, `
			UPDATE session_turn_leases
			SET status = 'stopping', stop_requested = 1, stop_reason = ?, updated_at = CURRENT_TIMESTAMP
			WHERE user_id = ? AND agent_id = ? AND session_key = ? AND turn_id = ?`,
			reason, userID, agentID, sessionKey, turnID)
		if err != nil {
			return nil, err
		}
		row = d.db.QueryRowContext(ctx, `
			SELECT user_id, agent_id, session_key, turn_id, holder_id, status, stop_requested, stop_reason, started_at, updated_at, expires_at
			FROM session_turn_leases
			WHERE user_id = ? AND agent_id = ? AND session_key = ? AND turn_id = ?`,
			userID, agentID, sessionKey, turnID)
	}
	return scanSessionTurnLease(row)
}

func scanSessionTurnLease(row *sql.Row) (*SessionTurnLeaseRecord, error) {
	var rec SessionTurnLeaseRecord
	var stopRequested int
	if err := row.Scan(&rec.UserID, &rec.AgentID, &rec.SessionKey, &rec.TurnID, &rec.HolderID, &rec.Status, &stopRequested, &rec.StopReason, &rec.StartedAt, &rec.UpdatedAt, &rec.ExpiresAt); err != nil {
		return nil, err
	}
	rec.StopRequested = stopRequested != 0
	return &rec, nil
}

func (d *DBStore) ReleaseSessionTurnLease(ctx context.Context, userID, agentID, sessionKey, turnID, holderID string) error {
	if d.dialect == "postgres" {
		_, err := d.db.ExecContext(ctx, `
			DELETE FROM session_turn_leases
			WHERE user_id = $1 AND agent_id = $2 AND session_key = $3 AND turn_id = $4 AND holder_id = $5`,
			userID, agentID, sessionKey, turnID, holderID)
		return err
	}
	_, err := d.db.ExecContext(ctx, `
		DELETE FROM session_turn_leases
		WHERE user_id = ? AND agent_id = ? AND session_key = ? AND turn_id = ? AND holder_id = ?`,
		userID, agentID, sessionKey, turnID, holderID)
	return err
}

var _ SessionTurnLeaseStore = (*DBStore)(nil)
