package store

import (
	"context"
	"database/sql"
	"time"
)

type SystemLeaseStore interface {
	AcquireSystemLease(ctx context.Context, name, holderID string, ttl time.Duration) (bool, error)
	RenewSystemLease(ctx context.Context, name, holderID string, ttl time.Duration) (bool, error)
	ReleaseSystemLease(ctx context.Context, name, holderID string) error
}

func (d *DBStore) AcquireSystemLease(ctx context.Context, name, holderID string, ttl time.Duration) (bool, error) {
	now := time.Now().UTC()
	expires := now.Add(ttl)
	if d.dialect == "postgres" {
		res, err := d.db.ExecContext(ctx,
			`INSERT INTO system_leases (name, holder_id, expires_at)
				VALUES ($1, $2, $3)
				ON CONFLICT (name) DO UPDATE
				SET holder_id = EXCLUDED.holder_id, expires_at = EXCLUDED.expires_at
				WHERE system_leases.expires_at < $4 OR system_leases.holder_id = $2`,
			name, holderID, expires, now)
		if err != nil {
			return false, err
		}
		n, _ := res.RowsAffected()
		return n > 0, nil
	}
	res, err := d.db.ExecContext(ctx,
		`INSERT INTO system_leases (name, holder_id, expires_at)
			VALUES (?, ?, ?)
			ON CONFLICT (name) DO UPDATE
			SET holder_id = excluded.holder_id, expires_at = excluded.expires_at
			WHERE system_leases.expires_at < ? OR system_leases.holder_id = ?`,
		name, holderID, expires, now, holderID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (d *DBStore) RenewSystemLease(ctx context.Context, name, holderID string, ttl time.Duration) (bool, error) {
	expires := time.Now().UTC().Add(ttl)
	var res sql.Result
	var err error
	if d.dialect == "postgres" {
		res, err = d.db.ExecContext(ctx,
			`UPDATE system_leases SET expires_at = $1 WHERE name = $2 AND holder_id = $3`,
			expires, name, holderID)
	} else {
		res, err = d.db.ExecContext(ctx,
			`UPDATE system_leases SET expires_at = ? WHERE name = ? AND holder_id = ?`,
			expires, name, holderID)
	}
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (d *DBStore) ReleaseSystemLease(ctx context.Context, name, holderID string) error {
	var err error
	if d.dialect == "postgres" {
		_, err = d.db.ExecContext(ctx,
			`DELETE FROM system_leases WHERE name = $1 AND holder_id = $2`, name, holderID)
	} else {
		_, err = d.db.ExecContext(ctx,
			`DELETE FROM system_leases WHERE name = ? AND holder_id = ?`, name, holderID)
	}
	return err
}

var _ SystemLeaseStore = (*DBStore)(nil)
