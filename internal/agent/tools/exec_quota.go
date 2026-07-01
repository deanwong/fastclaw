package tools

import (
	"context"
	"fmt"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/logx"
	"github.com/fastclaw-ai/fastclaw/internal/store"
	"github.com/fastclaw-ai/fastclaw/internal/workspace"
)

func (r *Registry) beforeExecQuotaCheck(ctx context.Context) error {
	if r == nil {
		return nil
	}
	if enabled, err := r.workspaceQuotaEnabled(ctx); err != nil {
		logx.Warn(ctx, "exec workspace quota settings lookup failed", "error", err)
		if r.shouldFailClosedOnExecQuotaError(ctx) {
			return fmt.Errorf("%w: workspace quota status unavailable; try again later or contact an admin", workspace.ErrQuotaExceeded)
		}
		return nil
	} else if !enabled {
		return nil
	}
	quota, err := r.evaluateCurrentWorkspaceQuota(ctx)
	if err != nil {
		logx.Warn(ctx, "exec workspace quota precheck failed", "error", err)
		if r.shouldFailClosedOnExecQuotaError(ctx) {
			return fmt.Errorf("%w: workspace quota status unavailable; try again later or contact an admin", workspace.ErrQuotaExceeded)
		}
		return nil
	}
	if quota != nil && quota.EnforcementMode == store.WorkspaceFSQuotaModeBlock && quota.State == store.WorkspaceFSQuotaStateBlocked {
		return fmt.Errorf("%w: workspace quota exceeded; delete or archive files, or contact an admin", workspace.ErrQuotaExceeded)
	}
	return nil
}

func (r *Registry) rejectBackgroundExecIfQuotaBlockMode(ctx context.Context) error {
	if r == nil || r.workspaceUsage == nil {
		return nil
	}
	if enabled, err := r.workspaceQuotaEnabled(ctx); err != nil {
		logx.Warn(ctx, "background exec workspace quota settings lookup failed", "error", err)
		return nil
	} else if !enabled {
		return nil
	}
	ts := r.turnState(ctx)
	if ts == nil || ts.ChatterUserID == "" {
		return nil
	}
	quota, err := r.workspaceUsage.GetWorkspaceFSUserQuota(ctx, ts.ChatterUserID)
	if err != nil {
		logx.Warn(ctx, "background exec workspace quota lookup failed", "error", err)
		return nil
	}
	if quota.EnforcementMode == store.WorkspaceFSQuotaModeBlock && quota.HardLimitBytes > 0 {
		return fmt.Errorf("%w: run_in_background is disabled while workspace quota block mode is enabled because background writes cannot be post-scanned reliably", workspace.ErrQuotaExceeded)
	}
	return nil
}

func (r *Registry) afterExecQuotaCheck(ctx context.Context) {
	if r == nil {
		return
	}
	if enabled, err := r.workspaceQuotaEnabled(ctx); err != nil {
		logx.Warn(ctx, "exec workspace quota settings lookup failed", "error", err)
		return
	} else if !enabled {
		return
	}
	quota, err := r.evaluateCurrentWorkspaceQuota(ctx)
	if err != nil {
		logx.Warn(ctx, "exec workspace quota postcheck failed", "error", err)
		return
	}
	if quota != nil && quota.State == store.WorkspaceFSQuotaStateBlocked {
		logx.Warn(ctx, "exec workspace quota blocked user",
			"user_id", quota.UserID,
			"evaluated_bytes", quota.LastEvaluatedBytes,
			"hard_limit_bytes", quota.HardLimitBytes,
			"reason", quota.BlockedReason)
	}
}

func (r *Registry) evaluateCurrentWorkspaceQuota(ctx context.Context) (*store.WorkspaceFSUserQuota, error) {
	if r.workspaceUsage == nil || r.workspaceStore == nil {
		return nil, nil
	}
	ts := r.turnState(ctx)
	if ts == nil || ts.ChatterUserID == "" || ts.AgentID == "" || ts.SessionID == "" {
		return nil, nil
	}
	scoper, ok := r.workspaceStore.(workspace.SessionScoper)
	if !ok {
		return r.workspaceUsage.EvaluateWorkspaceFSUserQuota(ctx, ts.ChatterUserID)
	}
	_, err := workspace.ScanSessionUsage(ctx, scoper, r.workspaceUsage, store.WorkspaceFSSessionCandidate{
		UserID:       ts.ChatterUserID,
		AgentID:      ts.AgentID,
		SessionID:    ts.SessionID,
		ProjectID:    ts.ProjectID,
		LastActiveAt: time.Now().UTC(),
	})
	if err != nil {
		return nil, err
	}
	return r.workspaceUsage.EvaluateWorkspaceFSUserQuota(ctx, ts.ChatterUserID)
}

func (r *Registry) shouldFailClosedOnExecQuotaError(ctx context.Context) bool {
	if r == nil || r.workspaceUsage == nil {
		return false
	}
	enabled, err := r.workspaceQuotaEnabled(ctx)
	if err != nil || !enabled {
		return false
	}
	ts := r.turnState(ctx)
	if ts == nil || ts.ChatterUserID == "" {
		return false
	}
	quota, err := r.workspaceUsage.GetWorkspaceFSUserQuota(ctx, ts.ChatterUserID)
	if err != nil {
		logx.Warn(ctx, "exec workspace quota config lookup failed", "error", err)
		return false
	}
	return quota.EnforcementMode == store.WorkspaceFSQuotaModeBlock && quota.HardLimitBytes > 0
}

func (r *Registry) workspaceQuotaEnabled(ctx context.Context) (bool, error) {
	if r == nil || r.workspaceUsage == nil {
		return false, nil
	}
	settings, err := r.workspaceUsage.GetWorkspaceFSQuotaSettings(ctx)
	if err != nil {
		return false, err
	}
	return settings.Enabled, nil
}
