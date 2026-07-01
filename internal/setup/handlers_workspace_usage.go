package setup

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/fastclaw-ai/fastclaw/internal/auth"
	"github.com/fastclaw-ai/fastclaw/internal/store"
)

type workspaceQuotaSettingsReq struct {
	Enabled         bool   `json:"enabled"`
	HardLimitBytes  int64  `json:"hardLimitBytes"`
	EnforcementMode string `json:"enforcementMode"`
}

type workspaceQuotaSettingsResp struct {
	Enabled         bool   `json:"enabled"`
	HardLimitBytes  int64  `json:"hardLimitBytes"`
	EnforcementMode string `json:"enforcementMode"`
}

func (s *Server) handleGetWorkspaceUsage(w http.ResponseWriter, r *http.Request) {
	if s.workspaceUsage == nil {
		jsonResponse(w, http.StatusOK, map[string]any{
			"totals":      store.WorkspaceFSUsageTotals{},
			"topUsers":    []store.WorkspaceFSUsageRank{},
			"topAgents":   []store.WorkspaceFSUsageRank{},
			"topSessions": []store.WorkspaceFSSessionUsage{},
		})
		return
	}
	limit := limitFromQuery(r)
	totals, err := s.workspaceUsage.GetWorkspaceFSUsageTotals(r.Context())
	if err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	users, err := s.workspaceUsage.ListWorkspaceFSUserUsage(r.Context(), store.PagingOptions{Limit: limit})
	if err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	agents, err := s.workspaceUsage.ListWorkspaceFSAgentUsage(r.Context(), store.PagingOptions{Limit: limit})
	if err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	sessions, err := s.workspaceUsage.ListWorkspaceFSSessionUsage(r.Context(), store.WorkspaceFSSessionUsageQuery{Limit: limit})
	if err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	jsonResponse(w, http.StatusOK, map[string]any{
		"totals":      totals,
		"topUsers":    users,
		"topAgents":   agents,
		"topSessions": sessions,
	})
}

func (s *Server) handleListWorkspaceUsageUsers(w http.ResponseWriter, r *http.Request) {
	if s.workspaceUsage == nil {
		jsonResponse(w, http.StatusOK, map[string]any{"items": []store.WorkspaceFSUsageRank{}})
		return
	}
	items, err := s.workspaceUsage.ListWorkspaceFSUserUsage(r.Context(), store.PagingOptions{Limit: limitFromQuery(r), Offset: offsetFromQuery(r)})
	if err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	jsonResponse(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleListWorkspaceUsageQuotaUsers(w http.ResponseWriter, r *http.Request) {
	if s.workspaceUsage == nil {
		jsonResponse(w, http.StatusOK, map[string]any{"items": []map[string]any{}, "total": 0, "limit": limitFromQuery(r), "offset": offsetFromQuery(r), "query": ""})
		return
	}
	limit := limitFromQuery(r)
	offset := offsetFromQuery(r)
	query := strings.TrimSpace(r.URL.Query().Get("query"))
	users, total, err := s.accounts.ListPage(r.Context(), store.ListUsersOptions{
		Limit:           limit,
		Offset:          offset,
		IncludeAppUsers: false,
		Query:           query,
	})
	if err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	settings, err := s.loadWorkspaceQuotaSettings(r.Context())
	if err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	items := make([]map[string]any, 0, len(users))
	for _, user := range users {
		if user == nil {
			continue
		}
		rank, rankErr := s.workspaceUsage.GetWorkspaceFSUserUsage(r.Context(), user.ID)
		if rankErr != nil && !errors.Is(rankErr, sql.ErrNoRows) {
			jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": rankErr.Error()})
			return
		}
		quota, quotaErr := s.workspaceUsage.GetWorkspaceFSUserQuota(r.Context(), user.ID)
		if quotaErr != nil {
			jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": quotaErr.Error()})
			return
		}
		entry := map[string]any{
			"userId":              user.ID,
			"username":            user.Username,
			"displayName":         user.DisplayName,
			"email":               user.Email,
			"hardLimitBytes":      effectiveQuotaHardLimit(settings, quota),
			"enforcementMode":     effectiveQuotaMode(settings, quota),
			"userHardLimitBytes":  quota.HardLimitBytes,
			"userEnforcementMode": quota.EnforcementMode,
			"quotaState":          quota.State,
			"updatedAt":           quota.UpdatedAt,
			"updatedBy":           quota.UpdatedBy,
			"hotSizeBytes":        int64(0),
			"sessionCount":        int64(0),
			"fileCount":           int64(0),
			"dirCount":            int64(0),
			"quotaStatus":         store.WorkspaceFSQuotaUnlimited,
		}
		if rankErr == nil {
			entry["hotSizeBytes"] = rank.HotSizeBytes
			entry["sessionCount"] = rank.SessionCount
			entry["fileCount"] = rank.FileCount
			entry["dirCount"] = rank.DirCount
			entry["quotaStatus"] = rank.QuotaStatus
			entry["scannedAt"] = rank.ScannedAt
		}
		items = append(items, entry)
	}
	jsonResponse(w, http.StatusOK, map[string]any{
		"items":    items,
		"total":    total,
		"limit":    limit,
		"offset":   offset,
		"query":    query,
		"settings": settings,
	})
}

func (s *Server) handleListWorkspaceUsageUserSessions(w http.ResponseWriter, r *http.Request) {
	if s.workspaceUsage == nil {
		jsonResponse(w, http.StatusOK, map[string]any{"items": []store.WorkspaceFSSessionUsage{}})
		return
	}
	items, err := s.workspaceUsage.ListWorkspaceFSSessionUsage(r.Context(), store.WorkspaceFSSessionUsageQuery{
		UserID: r.PathValue("userId"),
		Limit:  limitFromQuery(r),
		Offset: offsetFromQuery(r),
	})
	if err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	jsonResponse(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleListWorkspaceUsageAgentSessions(w http.ResponseWriter, r *http.Request) {
	if s.workspaceUsage == nil {
		jsonResponse(w, http.StatusOK, map[string]any{"items": []store.WorkspaceFSSessionUsage{}})
		return
	}
	items, err := s.workspaceUsage.ListWorkspaceFSSessionUsage(r.Context(), store.WorkspaceFSSessionUsageQuery{
		AgentID: r.PathValue("agentId"),
		Limit:   limitFromQuery(r),
		Offset:  offsetFromQuery(r),
	})
	if err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	jsonResponse(w, http.StatusOK, map[string]any{"items": items})
}

type workspaceUsageQuotaReq struct {
	HardLimitBytes  int64  `json:"hardLimitBytes"`
	EnforcementMode string `json:"enforcementMode"`
}

func (s *Server) handlePutWorkspaceUsageUserQuota(w http.ResponseWriter, r *http.Request) {
	if s.workspaceUsage == nil {
		jsonResponse(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "workspace usage store not configured"})
		return
	}
	var req workspaceUsageQuotaReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid request"})
		return
	}
	if req.HardLimitBytes < 0 {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "hardLimitBytes must be >= 0"})
		return
	}
	ident, _ := auth.FromContext(r.Context())
	quota := &store.WorkspaceFSUserQuota{
		UserID:          r.PathValue("userId"),
		HardLimitBytes:  req.HardLimitBytes,
		EnforcementMode: req.EnforcementMode,
		UpdatedBy:       ident.UserID,
	}
	if err := s.workspaceUsage.SetWorkspaceFSUserQuota(r.Context(), quota); err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	saved, err := s.workspaceUsage.GetWorkspaceFSUserQuota(r.Context(), quota.UserID)
	if err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	jsonResponse(w, http.StatusOK, map[string]any{"ok": true, "quota": saved})
}

func (s *Server) handleGetWorkspaceUsageSettings(w http.ResponseWriter, r *http.Request) {
	settings, err := s.loadWorkspaceQuotaSettings(r.Context())
	if err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	jsonResponse(w, http.StatusOK, settings)
}

func (s *Server) handlePutWorkspaceUsageSettings(w http.ResponseWriter, r *http.Request) {
	var req workspaceQuotaSettingsReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid request"})
		return
	}
	if req.HardLimitBytes < 0 {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "hardLimitBytes must be >= 0"})
		return
	}
	rec := &store.ConfigRecord{
		Kind:    store.KindSetting,
		Name:    store.WorkspaceQuotaSettingsName,
		Enabled: true,
		Data: map[string]any{
			"enabled":         req.Enabled,
			"hardLimitBytes":  req.HardLimitBytes,
			"enforcementMode": req.EnforcementMode,
		},
	}
	if err := s.dataStore.SaveConfig(r.Context(), rec); err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	jsonResponse(w, http.StatusOK, workspaceQuotaSettingsResp{
		Enabled:         req.Enabled,
		HardLimitBytes:  req.HardLimitBytes,
		EnforcementMode: req.EnforcementMode,
	})
}

func (s *Server) loadWorkspaceQuotaSettings(ctx context.Context) (workspaceQuotaSettingsResp, error) {
	if s.dataStore == nil {
		return workspaceQuotaSettingsResp{Enabled: false}, nil
	}
	settings, err := s.workspaceUsage.GetWorkspaceFSQuotaSettings(ctx)
	if err != nil {
		return workspaceQuotaSettingsResp{}, err
	}
	return workspaceQuotaSettingsResp(settings), nil
}

func effectiveQuotaMode(settings workspaceQuotaSettingsResp, quota *store.WorkspaceFSUserQuota) string {
	if quota == nil {
		return settings.EnforcementMode
	}
	if quota.EnforcementMode != "" && quota.EnforcementMode != store.WorkspaceFSQuotaModeOff {
		return quota.EnforcementMode
	}
	return settings.EnforcementMode
}

func effectiveQuotaHardLimit(settings workspaceQuotaSettingsResp, quota *store.WorkspaceFSUserQuota) int64 {
	if quota == nil {
		return settings.HardLimitBytes
	}
	if quota.HardLimitBytes > 0 {
		return quota.HardLimitBytes
	}
	return settings.HardLimitBytes
}

func (s *Server) handleGetMyWorkspaceUsage(w http.ResponseWriter, r *http.Request) {
	if s.workspaceUsage == nil {
		jsonResponse(w, http.StatusOK, map[string]any{"rank": nil, "sessions": []store.WorkspaceFSSessionUsage{}})
		return
	}
	ident, _ := auth.FromContext(r.Context())
	rank, rankErr := s.workspaceUsage.GetWorkspaceFSUserUsage(r.Context(), ident.UserID)
	if rankErr != nil && !errors.Is(rankErr, sql.ErrNoRows) {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": rankErr.Error()})
		return
	}

	sessions, err := s.workspaceUsage.ListWorkspaceFSSessionUsage(r.Context(), store.WorkspaceFSSessionUsageQuery{
		UserID: ident.UserID,
		Limit:  limitFromQuery(r),
		Offset: offsetFromQuery(r),
	})
	if err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}

	if errors.Is(rankErr, sql.ErrNoRows) {
		jsonResponse(w, http.StatusOK, map[string]any{"rank": nil, "sessions": sessions})
		return
	}
	jsonResponse(w, http.StatusOK, map[string]any{"rank": rank, "sessions": sessions})
}
