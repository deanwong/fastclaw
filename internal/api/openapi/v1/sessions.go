package v1

import (
	"encoding/json"
	"errors"
	"net/http"
	"sort"

	"github.com/fastclaw-ai/fastclaw/internal/store"
)

type sessionResponse struct {
	ID           string  `json:"id"`
	Title        string  `json:"title,omitempty"`
	AgentID      string  `json:"agent_id"`
	Subject      Subject `json:"subject"`
	Channel      string  `json:"channel,omitempty"`
	AccountID    string  `json:"account_id,omitempty"`
	ChatID       string  `json:"chat_id,omitempty"`
	ProjectID    string  `json:"project_id,omitempty"`
	MessageCount int     `json:"message_count,omitempty"`
	UpdatedAt    int64   `json:"updated_at,omitempty"`
	Cursor       string  `json:"cursor,omitempty"`
}

func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	if !s.requireStore(w) {
		return
	}
	if _, ok := requireAdminKey(w, r); !ok {
		return
	}
	subj, _ := subjectFromContext(r.Context())
	agentID := r.PathValue("agent_id")
	if _, ok := s.ensureAgentExists(w, r, agentID); !ok {
		return
	}
	sessions, err := s.store.ListSessions(r.Context(), subj.UserID, agentID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error(), "server_error", "list_sessions_failed")
		return
	}
	sort.SliceStable(sessions, func(i, j int) bool {
		if sessions[i].UpdatedAt.Equal(sessions[j].UpdatedAt) {
			return sessions[i].Key > sessions[j].Key
		}
		return sessions[i].UpdatedAt.After(sessions[j].UpdatedAt)
	})
	cursor, err := decodeTupleCursor(r.URL.Query().Get("cursor"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid cursor", "invalid_request_error", "invalid_cursor")
		return
	}
	limit := parseLimit(r)
	items := make([]sessionResponse, 0)
	for _, meta := range sessions {
		if !afterTupleCursor(meta.UpdatedAt.Unix(), meta.Key, cursor) {
			continue
		}
		if len(items) >= limit {
			items = append(items, sessionResponse{
				ID:           meta.Key,
				Title:        meta.Title,
				AgentID:      agentID,
				Subject:      subj,
				Channel:      meta.Channel,
				AccountID:    meta.AccountID,
				ChatID:       meta.ChatID,
				ProjectID:    meta.ProjectID,
				MessageCount: meta.MessageCount,
				UpdatedAt:    unixTime(meta.UpdatedAt),
				Cursor:       encodeCursor(meta.UpdatedAt.Unix(), meta.Key),
			})
			break
		}
		items = append(items, sessionResponse{
			ID:           meta.Key,
			Title:        meta.Title,
			AgentID:      agentID,
			Subject:      subj,
			Channel:      meta.Channel,
			AccountID:    meta.AccountID,
			ChatID:       meta.ChatID,
			ProjectID:    meta.ProjectID,
			MessageCount: meta.MessageCount,
			UpdatedAt:    unixTime(meta.UpdatedAt),
			Cursor:       encodeCursor(meta.UpdatedAt.Unix(), meta.Key),
		})
	}
	var next any
	if len(items) > limit {
		items = items[:limit]
		next = items[len(items)-1].Cursor
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "next_cursor": next})
}

func (s *Server) handleRenameSession(w http.ResponseWriter, r *http.Request) {
	if !s.requireStore(w) {
		return
	}
	if _, ok := requireAdminKey(w, r); !ok {
		return
	}
	subj, _ := subjectFromContext(r.Context())
	agentID, sessionID := r.PathValue("agent_id"), r.PathValue("session_id")
	if _, ok := s.ensureAgentExists(w, r, agentID); !ok {
		return
	}
	var req struct {
		Title string `json:"title"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body", "invalid_request_error", "invalid_json")
		return
	}
	if _, err := s.store.GetSession(r.Context(), subj.UserID, agentID, sessionID); err != nil {
		writeError(w, http.StatusNotFound, "session not found", "not_found_error", "session_not_found")
		return
	}
	if err := s.store.RenameSession(r.Context(), subj.UserID, agentID, sessionID, req.Title); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error(), "server_error", "rename_session_failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"session": sessionResponse{ID: sessionID, Title: req.Title, AgentID: agentID, Subject: subj}})
}

func (s *Server) handleDeleteSession(w http.ResponseWriter, r *http.Request) {
	if !s.requireStore(w) {
		return
	}
	if _, ok := requireAdminKey(w, r); !ok {
		return
	}
	subj, _ := subjectFromContext(r.Context())
	agentID, sessionID := r.PathValue("agent_id"), r.PathValue("session_id")
	if _, ok := s.ensureAgentExists(w, r, agentID); !ok {
		return
	}
	if _, err := s.store.GetSession(r.Context(), subj.UserID, agentID, sessionID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "session not found", "not_found_error", "session_not_found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error(), "server_error", "get_session_failed")
		return
	}
	if err := s.store.DeleteSession(r.Context(), subj.UserID, agentID, sessionID); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error(), "server_error", "delete_session_failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": sessionID})
}

func (s *Server) handleListMessages(w http.ResponseWriter, r *http.Request) {
	if !s.requireStore(w) {
		return
	}
	if _, ok := requireAdminKey(w, r); !ok {
		return
	}
	subj, _ := subjectFromContext(r.Context())
	agentID, sessionID := r.PathValue("agent_id"), r.PathValue("session_id")
	if _, ok := s.ensureAgentExists(w, r, agentID); !ok {
		return
	}
	desc := r.URL.Query().Get("order") != "created_asc"
	cursorSeq, err := decodeIntCursor(r.URL.Query().Get("cursor"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid cursor", "invalid_request_error", "invalid_cursor")
		return
	}
	rows, err := s.store.ListSessionMessagesPage(r.Context(), store.SessionMessagesPageQuery{
		UserID:          subj.UserID,
		AgentID:         agentID,
		SessionKey:      sessionID,
		AfterSeq:        cursorSeq,
		Desc:            desc,
		Limit:           parseLimit(r) + 1,
		IncludeInternal: r.URL.Query().Get("include_internal") == "true",
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error(), "server_error", "list_messages_failed")
		return
	}
	limit := parseLimit(r)
	items := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		if len(items) >= limit {
			break
		}
		items = append(items, map[string]any{
			"id":            encodeCursor(row.Seq),
			"role":          row.Role,
			"content":       row.Content,
			"content_parts": row.ContentParts,
			"tool_calls":    row.ToolCalls,
			"tool_call_id":  row.ToolCallID,
			"name":          row.Name,
			"metadata":      row.Metadata,
			"thinking":      row.Thinking,
			"origin":        row.Origin,
			"turn_id":       row.TurnID,
			"created_at":    unixTime(row.Timestamp),
			"cursor":        encodeCursor(row.Seq),
		})
	}
	var next any
	if len(rows) > limit && len(items) > 0 {
		next = items[len(items)-1]["cursor"]
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "next_cursor": next})
}

func (s *Server) ensureAgentExists(w http.ResponseWriter, r *http.Request, agentID string) (*store.AgentRecord, bool) {
	ident, ok := requireAdminKey(w, r)
	if !ok {
		return nil, false
	}
	rec, err := s.store.GetAgent(r.Context(), agentID)
	if err != nil {
		writeError(w, http.StatusNotFound, "agent not found", "not_found_error", "agent_not_found")
		return nil, false
	}
	if rec.SourceType != "api_key" || rec.SourceID != ident.APIKeyID {
		writeError(w, http.StatusNotFound, "agent not found", "not_found_error", "agent_not_found")
		return nil, false
	}
	return rec, true
}
