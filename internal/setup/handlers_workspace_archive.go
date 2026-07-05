package setup

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/auth"
	"github.com/fastclaw-ai/fastclaw/internal/logx"
	"github.com/fastclaw-ai/fastclaw/internal/store"
)

type workspaceArchiveSessionReq struct {
	AgentID    string `json:"agentId"`
	SessionKey string `json:"sessionKey"`
}

func (s *Server) handleArchiveWorkspaceUsageUserSession(w http.ResponseWriter, r *http.Request) {
	var req workspaceArchiveSessionReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid request"})
		return
	}
	s.writeArchiveWorkspaceSessionResponse(w, r, r.PathValue("userId"), req)
}

func (s *Server) handleArchiveMyWorkspaceUsageSession(w http.ResponseWriter, r *http.Request) {
	var req workspaceArchiveSessionReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid request"})
		return
	}
	ident, ok := auth.FromContext(r.Context())
	if !ok || ident.UserID == "" {
		jsonResponse(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "unauthorized"})
		return
	}
	s.writeArchiveWorkspaceSessionResponse(w, r, ident.UserID, req)
}

func (s *Server) writeArchiveWorkspaceSessionResponse(w http.ResponseWriter, r *http.Request, userID string, req workspaceArchiveSessionReq) {
	rec, archived, status, err := s.archiveWorkspaceSession(r.Context(), userID, req)
	if err != nil {
		jsonResponse(w, status, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	jsonResponse(w, http.StatusOK, map[string]any{
		"ok":       true,
		"archived": archived,
		"archive":  rec,
	})
}

func (s *Server) archiveWorkspaceSession(ctx context.Context, userID string, req workspaceArchiveSessionReq) (*store.SessionArchiveRecord, bool, int, error) {
	if s.workspace == nil || s.workspace.Archive == nil || !s.workspace.Archive.Enabled() {
		return nil, false, http.StatusServiceUnavailable, errors.New("session archive is not enabled")
	}
	if s.dataStore == nil {
		return nil, false, http.StatusServiceUnavailable, errors.New("store not configured")
	}
	if userID == "" || req.AgentID == "" || req.SessionKey == "" {
		return nil, false, http.StatusBadRequest, errors.New("userId, agentId and sessionKey are required")
	}
	session, err := s.dataStore.GetSession(ctx, userID, req.AgentID, req.SessionKey)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, false, http.StatusNotFound, errors.New("session not found")
		}
		return nil, false, http.StatusInternalServerError, err
	}
	candidate := archiveCandidateForSession(userID, req, session)
	if err := s.workspace.Archive.ArchiveSession(ctx, candidate); err != nil {
		logx.Warn(ctx, "manual session archive failed",
			"userID", userID,
			"agentID", req.AgentID,
			"sessionID", req.SessionKey,
			"error", err)
		return nil, false, http.StatusInternalServerError, err
	}
	rec, err := s.dataStore.GetSessionArchive(ctx, userID, req.AgentID, req.SessionKey)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, false, http.StatusInternalServerError, err
	}
	archived := err == nil && rec.ArchiveStatus == store.SessionArchiveStatusArchived
	if archived {
		if err := s.markArchivedWorkspaceSessionNotPresent(ctx, userID, req, session.ProjectID); err != nil {
			return nil, false, http.StatusInternalServerError, err
		}
	}
	return rec, archived, http.StatusOK, nil
}

func archiveCandidateForSession(userID string, req workspaceArchiveSessionReq, session *store.SessionRecord) store.SessionArchiveCandidate {
	candidate := store.SessionArchiveCandidate{
		UserID:    userID,
		AgentID:   req.AgentID,
		SessionID: req.SessionKey,
	}
	if session != nil {
		candidate.ProjectID = session.ProjectID
		candidate.LastActiveAt = session.UpdatedAt
	}
	if candidate.LastActiveAt.IsZero() {
		candidate.LastActiveAt = time.Now().UTC()
	}
	return candidate
}

func (s *Server) markArchivedWorkspaceSessionNotPresent(ctx context.Context, userID string, req workspaceArchiveSessionReq, projectID string) error {
	if s.workspaceUsage == nil {
		return nil
	}
	now := time.Now().UTC()
	if err := s.workspaceUsage.UpsertWorkspaceFSSessionUsage(ctx, &store.WorkspaceFSSessionUsage{
		UserID:     userID,
		AgentID:    req.AgentID,
		SessionID:  req.SessionKey,
		ProjectID:  projectID,
		State:      store.WorkspaceFSUsageNotPresent,
		ScannedAt:  now,
		LastSeenAt: now,
	}); err != nil {
		return err
	}
	if _, err := s.workspaceUsage.EvaluateWorkspaceFSUserQuota(ctx, userID); err != nil {
		return err
	}
	return nil
}
