package v1

import (
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/store"
)

type sessionResponse struct {
	ID           string `json:"id"`
	Title        string `json:"title"`
	AgentID      string `json:"agent_id"`
	UserID       string `json:"user_id"`
	Channel      string `json:"channel,omitempty"`
	AccountID    string `json:"account_id,omitempty"`
	ChatID       string `json:"chat_id,omitempty"`
	ProjectID    string `json:"project_id,omitempty"`
	MessageCount int    `json:"message_count,omitempty"`
	UpdatedAt    int64  `json:"updated_at,omitempty"`
}

func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	b := bindRequest(r)
	if !s.requireStore(w) {
		return
	}
	if _, ok := requireAdminKey(w, r); !ok {
		return
	}
	subj, _ := subjectFromContext(r.Context())
	agentID := b.Path("agent_id")
	if _, ok := s.requireSubjectAgentReadable(w, r, subj, agentID); !ok {
		return
	}
	sessions, err := s.store.ListSessions(r.Context(), subj.UserID, agentID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error(), "server_error", "list_sessions_failed")
		return
	}
	sortOpt, ok := parseSessionSort(w, r)
	if !ok {
		return
	}
	sort.SliceStable(sessions, func(i, j int) bool {
		cmp := compareSessions(sessions[i], sessions[j], sortOpt.Field)
		if cmp == 0 {
			cmp = strings.Compare(sessions[i].Key, sessions[j].Key)
		}
		if sortOpt.Order == "asc" {
			return cmp < 0
		}
		return cmp > 0
	})
	page, err := b.Page()
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "invalid_request_error", "invalid_query")
		return
	}
	items := make([]sessionResponse, 0, len(sessions))
	for _, meta := range sessions {
		items = append(items, sessionResponse{
			ID:           meta.Key,
			Title:        meta.Title,
			AgentID:      agentID,
			UserID:       subj.UserID,
			Channel:      meta.Channel,
			AccountID:    meta.AccountID,
			ChatID:       meta.ChatID,
			ProjectID:    meta.ProjectID,
			MessageCount: meta.MessageCount,
			UpdatedAt:    unixTime(meta.UpdatedAt),
		})
	}
	total := len(items)
	offset := page.Offset
	if offset > total {
		offset = total
	}
	end := offset + page.Limit
	if end > total {
		end = total
	}
	writeJSON(w, http.StatusOK, map[string]any{"pager": pagerResponse{
		Total:      total,
		PageNo:     page.PageNo,
		PageSize:   page.PageSize,
		HasNext:    end < total,
		SortOption: sortOpt,
		Data:       items[offset:end],
	}})
}

func (s *Server) handleCreateSession(w http.ResponseWriter, r *http.Request) {
	b := bindRequest(r)
	if !s.requireStore(w) {
		return
	}
	if _, ok := requireAdminKey(w, r); !ok {
		return
	}
	subj, _ := subjectFromContext(r.Context())
	agentID := b.Path("agent_id")
	if _, ok := s.requireSubjectAgentReadable(w, r, subj, agentID); !ok {
		return
	}
	var req struct {
		Title     string `json:"title"`
		ProjectID string `json:"project_id"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := b.JSON(&req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body", "invalid_request_error", "invalid_json")
			return
		}
	}
	if req.ProjectID != "" {
		if _, err := s.store.GetProject(r.Context(), subj.UserID, agentID, req.ProjectID); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				writeError(w, http.StatusNotFound, "project not found", "not_found_error", "project_not_found")
				return
			}
			writeError(w, http.StatusInternalServerError, err.Error(), "server_error", "get_project_failed")
			return
		}
	}
	sessionID := newSessionKey()
	rec := &store.SessionRecord{
		Channel:   "api",
		ChatID:    sessionID,
		ProjectID: req.ProjectID,
	}
	if err := s.store.SaveSession(r.Context(), subj.UserID, agentID, sessionID, rec); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error(), "server_error", "create_session_failed")
		return
	}
	if strings.TrimSpace(req.Title) != "" {
		if err := s.store.RenameSession(r.Context(), subj.UserID, agentID, sessionID, req.Title); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error(), "server_error", "rename_session_failed")
			return
		}
	}
	writeJSON(w, http.StatusCreated, map[string]any{"session": sessionResponse{
		ID:        sessionID,
		Title:     req.Title,
		AgentID:   agentID,
		UserID:    subj.UserID,
		Channel:   "api",
		ChatID:    sessionID,
		ProjectID: req.ProjectID,
	}})
}

func (s *Server) handleRenameSession(w http.ResponseWriter, r *http.Request) {
	b := bindRequest(r)
	if !s.requireStore(w) {
		return
	}
	if _, ok := requireAdminKey(w, r); !ok {
		return
	}
	subj, _ := subjectFromContext(r.Context())
	agentID, sessionID := b.Path("agent_id"), b.Path("session_id")
	if _, ok := s.requireSubjectAgentReadable(w, r, subj, agentID); !ok {
		return
	}
	var req struct {
		Title string `json:"title"`
	}
	if err := b.JSON(&req); err != nil {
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
	writeJSON(w, http.StatusOK, map[string]any{"session": sessionResponse{ID: sessionID, Title: req.Title, AgentID: agentID, UserID: subj.UserID}})
}

func newSessionKey() string {
	id, err := newID("s-" + fmt.Sprintf("%d-", time.Now().UnixMilli()))
	if err != nil {
		return "s-" + fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return id
}

func (s *Server) handleDeleteSession(w http.ResponseWriter, r *http.Request) {
	b := bindRequest(r)
	if !s.requireStore(w) {
		return
	}
	if _, ok := requireAdminKey(w, r); !ok {
		return
	}
	subj, _ := subjectFromContext(r.Context())
	agentID, sessionID := b.Path("agent_id"), b.Path("session_id")
	if _, ok := s.requireSubjectAgentReadable(w, r, subj, agentID); !ok {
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
	b := bindRequest(r)
	if !s.requireStore(w) {
		return
	}
	if _, ok := requireAdminKey(w, r); !ok {
		return
	}
	subj, _ := subjectFromContext(r.Context())
	agentID, sessionID := b.Path("agent_id"), b.Path("session_id")
	if _, ok := s.requireSubjectAgentReadable(w, r, subj, agentID); !ok {
		return
	}
	cursor, err := b.CursorPage("created_desc")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "invalid_request_error", "invalid_query")
		return
	}
	desc := cursor.Order != "created_asc"
	cursorSeq, err := decodeSeqCursor(cursor.Cursor)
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
		Limit:           cursor.Limit + 1,
		IncludeInternal: cursor.IncludeInternal,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error(), "server_error", "list_messages_failed")
		return
	}
	items := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		if len(items) >= cursor.Limit {
			break
		}
		items = append(items, map[string]any{
			"id":            row.Seq,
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
			"cursor":        row.Seq,
		})
	}
	var next any
	if len(rows) > cursor.Limit && len(items) > 0 {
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

func parseSessionSort(w http.ResponseWriter, r *http.Request) (sortOption, bool) {
	b := bindRequest(r)
	field := b.QueryString("sort_field", "updated_at")
	switch field {
	case "updated_at", "id", "message_count":
	default:
		writeError(w, http.StatusBadRequest, "invalid sort_field", "invalid_request_error", "invalid_sort_field")
		return sortOption{}, false
	}
	order := strings.ToLower(b.QueryString("sort_order", "desc"))
	switch order {
	case "asc", "desc":
	default:
		writeError(w, http.StatusBadRequest, "invalid sort_order", "invalid_request_error", "invalid_sort_order")
		return sortOption{}, false
	}
	return sortOption{Field: field, Order: order}, true
}

func compareSessions(a, b store.SessionMeta, field string) int {
	switch field {
	case "id":
		return strings.Compare(a.Key, b.Key)
	case "message_count":
		return a.MessageCount - b.MessageCount
	case "updated_at":
		if a.UpdatedAt.Before(b.UpdatedAt) {
			return -1
		}
		if a.UpdatedAt.After(b.UpdatedAt) {
			return 1
		}
	}
	return 0
}

func decodeSeqCursor(raw string) (*int64, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	if seq, err := strconv.ParseInt(raw, 10, 64); err == nil {
		return &seq, nil
	}
	return nil, strconv.ErrSyntax
}

func (s *Server) requireSubjectAgentReadable(w http.ResponseWriter, r *http.Request, subj Subject, agentID string) (*store.AgentRecord, bool) {
	rec, err := s.store.GetAgent(r.Context(), agentID)
	if err != nil {
		writeError(w, http.StatusNotFound, "agent not found", "not_found_error", "agent_not_found")
		return nil, false
	}
	if !s.subjectCanAccessAgent(r, subj, rec) {
		writeError(w, http.StatusNotFound, "agent not found", "not_found_error", "agent_not_found")
		return nil, false
	}
	return rec, true
}
