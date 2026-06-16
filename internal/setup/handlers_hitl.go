package setup

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/store"
)

// handleGetHITLRequest returns the current state of a HITL request.
// Used by the frontend to check whether it's still pending (on SSE
// reconnect) and to render the form schema.
//
//	GET /api/agents/{id}/hitl/{requestId}
func (s *Server) handleGetHITLRequest(w http.ResponseWriter, r *http.Request) {
	agentID := r.PathValue("id")
	requestID := r.PathValue("requestId")
	if agentID == "" || requestID == "" {
		http.Error(w, "agent id and request id are required", http.StatusBadRequest)
		return
	}
	if s.dataStore == nil {
		http.Error(w, "store not available", http.StatusServiceUnavailable)
		return
	}
	req, err := s.dataStore.GetHITLRequest(r.Context(), requestID)
	if err != nil {
		if err == store.ErrNotFound {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	// Security: the request must belong to the agent the caller is
	// accessing. A request that belongs to another agent should be
	// invisible to this caller even if they know the request ID.
	if req.AgentID != agentID {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{ //nolint:errcheck
		"id":         req.ID,
		"sessionKey": req.SessionKey,
		"turnNonce":  req.TurnNonce,
		"prompt":     req.Prompt,
		"schema":     req.Schema,
		"status":     req.Status,
		"response":   req.Response,
		"expiresAt":  req.ExpiresAt,
		"createdAt":  req.CreatedAt,
	})
}

// handleSubmitHITLResponse records the human's response for a pending
// HITL request. The polling loop inside request_human_input will
// detect the status change on its next 2-second tick and unblock.
//
//	POST /api/agents/{id}/hitl/{requestId}
//	Body: {"response": "..."}  or a flat JSON object matching the form schema
func (s *Server) handleSubmitHITLResponse(w http.ResponseWriter, r *http.Request) {
	agentID := r.PathValue("id")
	requestID := r.PathValue("requestId")
	if agentID == "" || requestID == "" {
		http.Error(w, "agent id and request id are required", http.StatusBadRequest)
		return
	}
	if s.dataStore == nil {
		http.Error(w, "store not available", http.StatusServiceUnavailable)
		return
	}

	// Decode the response body. Accept any valid JSON object; store it
	// verbatim so the tool gets exactly what the user submitted.
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "invalid JSON body", http.StatusBadRequest)
		return
	}
	rawResponse, err := json.Marshal(body)
	if err != nil {
		http.Error(w, "marshal error", http.StatusInternalServerError)
		return
	}

	req, err := s.dataStore.GetHITLRequest(r.Context(), requestID)
	if err != nil {
		if err == store.ErrNotFound {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if req.AgentID != agentID {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if req.Status != "pending" {
		// Already submitted or timed out — idempotent 200 so the UI
		// doesn't show a confusing error if the user double-submits.
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"ok": true, "status": req.Status}) //nolint:errcheck
		return
	}
	if time.Now().After(req.ExpiresAt) {
		req.Status = "timeout"
		_ = s.dataStore.UpdateHITLRequest(r.Context(), req)
		http.Error(w, "request expired", http.StatusGone)
		return
	}

	req.Status = "submitted"
	req.Response = string(rawResponse)
	if err := s.dataStore.UpdateHITLRequest(r.Context(), req); err != nil {
		http.Error(w, "update failed", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"ok": true}) //nolint:errcheck
}

// handleListPendingHITLRequests returns any pending HITL requests for a
// session, so the frontend can re-render the form after an SSE reconnect.
//
//	GET /api/agents/{id}/hitl?sessionId=...
func (s *Server) handleListPendingHITLRequests(w http.ResponseWriter, r *http.Request) {
	agentID := r.PathValue("id")
	sessionKey := r.URL.Query().Get("sessionId")
	if agentID == "" {
		http.Error(w, "agent id required", http.StatusBadRequest)
		return
	}
	if s.dataStore == nil {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"requests": []any{}}) //nolint:errcheck
		return
	}
	reqs, err := s.dataStore.ListPendingHITLRequests(r.Context(), agentID, sessionKey)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	out := make([]map[string]any, 0, len(reqs))
	for _, req := range reqs {
		out = append(out, map[string]any{
			"id":        req.ID,
			"prompt":    req.Prompt,
			"schema":    req.Schema,
			"status":    req.Status,
			"expiresAt": req.ExpiresAt,
		})
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"requests": out}) //nolint:errcheck
}
