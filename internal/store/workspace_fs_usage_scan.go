package store

import (
	"database/sql"
	"time"
)

func scanWorkspaceFSUsageRank(rows *sql.Rows, withQuota bool) (WorkspaceFSUsageRank, error) {
	var r WorkspaceFSUsageRank
	var scanned any
	if withQuota {
		if err := rows.Scan(
			&r.Key, &r.HotSizeBytes, &r.FileCount, &r.DirCount, &r.SessionCount, &scanned,
			&r.SoftLimitBytes, &r.HardLimitBytes, &r.EnforcementMode, &r.QuotaState, &r.LastEvaluatedBytes,
		); err != nil {
			return WorkspaceFSUsageRank{}, err
		}
		r.QuotaStatus = WorkspaceFSQuotaStatus(r.HotSizeBytes, r.SoftLimitBytes)
	} else {
		if err := rows.Scan(&r.Key, &r.HotSizeBytes, &r.FileCount, &r.DirCount, &r.SessionCount, &scanned); err != nil {
			return WorkspaceFSUsageRank{}, err
		}
	}
	r.ScannedAt = workspaceFSTimeFromDB(scanned)
	return r, nil
}

func scanWorkspaceFSSessionUsage(rows *sql.Rows) (WorkspaceFSSessionUsage, error) {
	var rec WorkspaceFSSessionUsage
	var scannedAt, lastSeenAt, updatedAt any
	if err := rows.Scan(
		&rec.UserID, &rec.AgentID, &rec.SessionID, &rec.ProjectID, &rec.State, &rec.HotSizeBytes,
		&rec.FileCount, &rec.DirCount, &scannedAt, &lastSeenAt, &rec.ErrorMessage, &updatedAt,
		&rec.SoftLimitBytes,
	); err != nil {
		return WorkspaceFSSessionUsage{}, err
	}
	rec.ScannedAt = workspaceFSTimeFromDB(scannedAt)
	rec.LastSeenAt = workspaceFSTimeFromDB(lastSeenAt)
	rec.UpdatedAt = workspaceFSTimeFromDB(updatedAt)
	rec.QuotaStatus = WorkspaceFSQuotaStatus(rec.HotSizeBytes, rec.SoftLimitBytes)
	return rec, nil
}

func workspaceFSTimeFromDB(v any) time.Time {
	switch t := v.(type) {
	case nil:
		return time.Time{}
	case time.Time:
		return t
	case string:
		return parseTimeString(t)
	case []byte:
		return parseTimeString(string(t))
	default:
		return time.Time{}
	}
}
