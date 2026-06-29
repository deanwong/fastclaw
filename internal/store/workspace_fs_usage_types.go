package store

import (
	"context"
	"time"
)

const (
	WorkspaceFSUsageHot        = "hot"
	WorkspaceFSUsageNotPresent = "not_present"
	WorkspaceFSUsageScanFailed = "scan_failed"

	WorkspaceFSQuotaUnlimited = "unlimited"
	WorkspaceFSQuotaOK        = "ok"
	WorkspaceFSQuotaWarning   = "warning"
	WorkspaceFSQuotaOver      = "over"
)

type WorkspaceFSSessionCandidate struct {
	UserID       string
	AgentID      string
	SessionID    string
	ProjectID    string
	LastActiveAt time.Time
}

type WorkspaceFSSessionUsage struct {
	UserID         string    `json:"userId"`
	AgentID        string    `json:"agentId"`
	SessionID      string    `json:"sessionId"`
	ProjectID      string    `json:"projectId,omitempty"`
	State          string    `json:"scanState"`
	HotSizeBytes   int64     `json:"hotSizeBytes"`
	FileCount      int64     `json:"fileCount"`
	DirCount       int64     `json:"dirCount"`
	ScannedAt      time.Time `json:"scannedAt"`
	LastSeenAt     time.Time `json:"lastSeenAt"`
	ErrorMessage   string    `json:"errorMessage,omitempty"`
	UpdatedAt      time.Time `json:"updatedAt"`
	SoftLimitBytes int64     `json:"softLimitBytes"`
	QuotaStatus    string    `json:"quotaStatus"`
}

type WorkspaceFSUsageTotals struct {
	HotSizeBytes int64     `json:"hotSizeBytes"`
	FileCount    int64     `json:"fileCount"`
	DirCount     int64     `json:"dirCount"`
	SessionCount int64     `json:"sessionCount"`
	ScannedAt    time.Time `json:"scannedAt,omitempty"`
}

type WorkspaceFSUsageRank struct {
	Key            string    `json:"key"`
	HotSizeBytes   int64     `json:"hotSizeBytes"`
	FileCount      int64     `json:"fileCount"`
	DirCount       int64     `json:"dirCount"`
	SessionCount   int64     `json:"sessionCount"`
	ScannedAt      time.Time `json:"scannedAt,omitempty"`
	SoftLimitBytes int64     `json:"softLimitBytes,omitempty"`
	QuotaStatus    string    `json:"quotaStatus,omitempty"`
}

type WorkspaceFSSessionUsageQuery struct {
	UserID  string
	AgentID string
	Limit   int
	Offset  int
}

type WorkspaceFSUserQuota struct {
	UserID         string    `json:"userId"`
	SoftLimitBytes int64     `json:"softLimitBytes"`
	UpdatedAt      time.Time `json:"updatedAt"`
	UpdatedBy      string    `json:"updatedBy"`
}

type WorkspaceFSUsageStore interface {
	ListWorkspaceFSUsageCandidates(ctx context.Context, staleBefore time.Time, limit int) ([]WorkspaceFSSessionCandidate, error)
	UpsertWorkspaceFSSessionUsage(ctx context.Context, rec *WorkspaceFSSessionUsage) error
	GetWorkspaceFSUsageTotals(ctx context.Context) (WorkspaceFSUsageTotals, error)
	GetWorkspaceFSUserUsage(ctx context.Context, userID string) (WorkspaceFSUsageRank, error)
	ListWorkspaceFSUserUsage(ctx context.Context, opts PagingOptions) ([]WorkspaceFSUsageRank, error)
	ListWorkspaceFSAgentUsage(ctx context.Context, opts PagingOptions) ([]WorkspaceFSUsageRank, error)
	ListWorkspaceFSSessionUsage(ctx context.Context, q WorkspaceFSSessionUsageQuery) ([]WorkspaceFSSessionUsage, error)
	GetWorkspaceFSUserQuota(ctx context.Context, userID string) (*WorkspaceFSUserQuota, error)
	SetWorkspaceFSUserQuota(ctx context.Context, quota *WorkspaceFSUserQuota) error
}

func WorkspaceFSQuotaStatus(usageBytes, softLimitBytes int64) string {
	if softLimitBytes <= 0 {
		return WorkspaceFSQuotaUnlimited
	}
	if usageBytes >= softLimitBytes {
		return WorkspaceFSQuotaOver
	}
	if usageBytes*100 >= softLimitBytes*80 {
		return WorkspaceFSQuotaWarning
	}
	return WorkspaceFSQuotaOK
}

var _ WorkspaceFSUsageStore = (*DBStore)(nil)
