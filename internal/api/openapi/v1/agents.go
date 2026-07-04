package v1

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sort"
	"strings"

	"github.com/fastclaw-ai/fastclaw/internal/auth"
	"github.com/fastclaw-ai/fastclaw/internal/store"
)

type agentResponse struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Model       string `json:"model,omitempty"`
	Visibility  string `json:"visibility"`
	IsPublic    bool   `json:"is_public"`
	CreatedAt   int64  `json:"created_at,omitempty"`
	UpdatedAt   int64  `json:"updated_at,omitempty"`
}

func (s *Server) handleListAgents(w http.ResponseWriter, r *http.Request) {
	if !s.requireStore(w) {
		return
	}
	if _, ok := requireAdminKey(w, r); !ok {
		return
	}
	subj, ok := s.resolveSubject(w, r)
	if !ok {
		return
	}
	agents, err := s.store.ListAllAgents(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error(), "server_error", "list_agents_failed")
		return
	}
	sort.SliceStable(agents, func(i, j int) bool {
		if agents[i].CreatedAt.Equal(agents[j].CreatedAt) {
			return agents[i].ID > agents[j].ID
		}
		return agents[i].CreatedAt.After(agents[j].CreatedAt)
	})
	offset := parseOffset(r)
	limit := parseLimit(r)
	filtered := make([]agentResponse, 0, len(agents))
	for _, ag := range agents {
		if !s.subjectCanAccessAgent(r, subj, &ag) {
			continue
		}
		filtered = append(filtered, s.agentDTO(ag))
	}
	total := len(filtered)
	if offset > total {
		offset = total
	}
	end := offset + limit
	if end > total {
		end = total
	}
	pageNo := offset/limit + 1
	writeJSON(w, http.StatusOK, map[string]any{"pager": pagerResponse{
		Total:      total,
		PageNo:     pageNo,
		PageSize:   limit,
		HasNext:    end < total,
		SortOption: sortOption{Field: "created_at", Order: "desc"},
		Data:       filtered[offset:end],
	}})
}

func (s *Server) subjectCanAccessAgent(r *http.Request, subj Subject, rec *store.AgentRecord) bool {
	if rec == nil || subj.UserID == "" {
		return false
	}
	if ident, ok := auth.FromContext(r.Context()); ok &&
		ident.AuthMethod == "apikey" &&
		rec.SourceType == "api_key" &&
		rec.SourceID == ident.APIKeyID {
		return true
	}
	if rec.UserID == subj.UserID {
		return true
	}
	switch rec.Visibility {
	case store.AgentVisibilityPublic:
		return true
	case store.AgentVisibilityRestricted:
		if s.store == nil {
			return false
		}
		ok, err := s.store.UserCanAccessAgentACL(r.Context(), rec.ID, subj.UserID)
		return err == nil && ok
	default:
		return false
	}
}

func (s *Server) handleCreateAgent(w http.ResponseWriter, r *http.Request) {
	if !s.requireStore(w) {
		return
	}
	ident, ok := requireAdminKey(w, r)
	if !ok {
		return
	}
	var req struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Model       string `json:"model"`
	}
	if ok := decodeAgentBody(w, r, &req); !ok {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		writeError(w, http.StatusBadRequest, "name is required", "invalid_request_error", "name_required")
		return
	}
	id, err := newID("agt_")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error(), "server_error", "id_generation_failed")
		return
	}
	rec := &store.AgentRecord{
		ID:         id,
		UserID:     ident.UserID,
		Name:       req.Name,
		Config:     map[string]interface{}{},
		Visibility: store.AgentVisibilityPrivate,
		SourceType: "api_key",
		SourceID:   ident.APIKeyID,
	}
	if req.Description != "" {
		rec.Config["description"] = req.Description
	}
	if req.Model != "" {
		rec.Config["model"] = req.Model
	}
	if err := s.store.SaveAgent(r.Context(), rec); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error(), "server_error", "create_agent_failed")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"agent": s.agentDTO(*rec)})
}

func (s *Server) handleGetAgent(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.getAgentForV1(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"agent": s.agentDTO(*rec)})
}

func (s *Server) handleUpdateAgent(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.getAgentForV1(w, r)
	if !ok {
		return
	}
	var req struct {
		Name        *string `json:"name"`
		Description *string `json:"description"`
		Model       *string `json:"model"`
		Visibility  *string `json:"visibility"`
		IsPublic    *bool   `json:"is_public"`
	}
	if ok := decodeAgentBody(w, r, &req); !ok {
		return
	}
	if req.Name != nil {
		rec.Name = strings.TrimSpace(*req.Name)
		if rec.Name == "" {
			writeError(w, http.StatusBadRequest, "name is required", "invalid_request_error", "name_required")
			return
		}
	}
	if req.Description != nil {
		if rec.Config == nil {
			rec.Config = map[string]interface{}{}
		}
		if *req.Description == "" {
			delete(rec.Config, "description")
		} else {
			rec.Config["description"] = *req.Description
		}
	}
	if req.Model != nil {
		if rec.Config == nil {
			rec.Config = map[string]interface{}{}
		}
		if *req.Model == "" {
			delete(rec.Config, "model")
		} else {
			rec.Config["model"] = *req.Model
		}
	}
	if req.Visibility != nil {
		rec.Visibility = strings.TrimSpace(*req.Visibility)
	}
	if req.IsPublic != nil {
		rec.IsPublic = *req.IsPublic
	}
	if err := s.store.SaveAgent(r.Context(), rec); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error(), "server_error", "update_agent_failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"agent": s.agentDTO(*rec)})
}

func (s *Server) handleDeleteAgent(w http.ResponseWriter, r *http.Request) {
	if !s.allowAgentDelete {
		writeError(w, http.StatusNotFound, "agent not found", "not_found_error", "agent_not_found")
		return
	}
	rec, ok := s.getAgentForV1(w, r)
	if !ok {
		return
	}
	if err := s.store.DeleteAgent(r.Context(), rec.ID); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error(), "server_error", "delete_agent_failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": rec.ID})
}

func (s *Server) getAgentForV1(w http.ResponseWriter, r *http.Request) (*store.AgentRecord, bool) {
	if !s.requireStore(w) {
		return nil, false
	}
	ident, ok := requireAdminKey(w, r)
	if !ok {
		return nil, false
	}
	id := r.PathValue("agent_id")
	rec, err := s.store.GetAgent(r.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "agent not found", "not_found_error", "agent_not_found")
			return nil, false
		}
		writeError(w, http.StatusInternalServerError, err.Error(), "server_error", "get_agent_failed")
		return nil, false
	}
	if rec.SourceType != "api_key" || rec.SourceID != ident.APIKeyID {
		writeError(w, http.StatusNotFound, "agent not found", "not_found_error", "agent_not_found")
		return nil, false
	}
	return rec, true
}

func (s *Server) agentDTO(ag store.AgentRecord) agentResponse {
	desc, _ := ag.Config["description"].(string)
	model, _ := ag.Config["model"].(string)
	return agentResponse{
		ID:          ag.ID,
		Name:        ag.Name,
		Description: desc,
		Model:       model,
		Visibility:  ag.Visibility,
		IsPublic:    ag.IsPublic,
		CreatedAt:   unixTime(ag.CreatedAt),
		UpdatedAt:   unixTime(ag.UpdatedAt),
	}
}

func afterTupleCursor(ts int64, id string, cursor *tupleCursor) bool {
	if cursor == nil {
		return true
	}
	if ts < cursor.Timestamp {
		return true
	}
	return ts == cursor.Timestamp && id < cursor.ID
}

func decodeAgentBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body", "invalid_request_error", "invalid_json")
		return false
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body", "invalid_request_error", "invalid_json")
		return false
	}
	if _, ok := raw["source"]; ok {
		writeError(w, http.StatusBadRequest, "source is managed by the protocol layer", "invalid_request_error", "source_not_allowed")
		return false
	}
	if err := json.NewDecoder(bytes.NewReader(body)).Decode(dst); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body", "invalid_request_error", "invalid_json")
		return false
	}
	return true
}
