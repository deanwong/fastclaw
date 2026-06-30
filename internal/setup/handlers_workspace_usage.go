package setup

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/fastclaw-ai/fastclaw/internal/auth"
	"github.com/fastclaw-ai/fastclaw/internal/store"
)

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
	SoftLimitBytes  int64  `json:"softLimitBytes"`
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
	if req.SoftLimitBytes < 0 {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "softLimitBytes must be >= 0"})
		return
	}
	if req.HardLimitBytes < 0 {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "hardLimitBytes must be >= 0"})
		return
	}
	ident, _ := auth.FromContext(r.Context())
	quota := &store.WorkspaceFSUserQuota{
		UserID:          r.PathValue("userId"),
		SoftLimitBytes:  req.SoftLimitBytes,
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
