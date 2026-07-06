package setup

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/auth"
	"github.com/fastclaw-ai/fastclaw/internal/scope"
	"github.com/fastclaw-ai/fastclaw/internal/store"
)

const (
	PlatformAssistantAgentID       = "agt_platform_skillrun"
	platformAssistantMarkerName    = "agents.platformDefault"
	defaultPlatformAssistantName   = "Platform Assistant"
	defaultPlatformAssistantUserID = "system"
)

type platformAssistantMarker struct {
	AgentID   string `json:"agentId"`
	CreatedBy string `json:"createdBy,omitempty"`
	UpdatedAt string `json:"updatedAt,omitempty"`
}

type platformAssistantACLInput struct {
	PrincipalType string `json:"principalType"`
	PrincipalID   string `json:"principalId"`
	Permission    string `json:"permission,omitempty"`
}

func (s *Server) handleGetPlatformAssistant(w http.ResponseWriter, r *http.Request) {
	marker, err := s.loadPlatformAssistantMarker(r)
	if err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if marker == nil {
		jsonResponse(w, http.StatusOK, map[string]any{"agent": nil, "initialized": false})
		return
	}
	if marker.AgentID != PlatformAssistantAgentID {
		jsonResponse(w, http.StatusConflict, map[string]any{"error": "platform assistant marker points to a different agent"})
		return
	}
	rec, err := s.dataStore.GetAgent(r.Context(), PlatformAssistantAgentID)
	if err != nil || rec == nil {
		jsonResponse(w, http.StatusConflict, map[string]any{"error": "platform assistant marker points to a missing agent"})
		return
	}
	jsonResponse(w, http.StatusOK, map[string]any{
		"agent":       s.platformAssistantResponse(r, rec),
		"initialized": true,
	})
}

func (s *Server) handleEnsurePlatformAssistant(w http.ResponseWriter, r *http.Request) {
	if !s.requireWritable(w, r) {
		return
	}
	var req struct {
		Visibility string `json:"visibility,omitempty"`
	}
	if r.Body != nil {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			jsonResponse(w, http.StatusBadRequest, map[string]any{"error": "invalid request"})
			return
		}
	}
	visibility := strings.TrimSpace(req.Visibility)
	if visibility == "" {
		visibility = store.AgentVisibilityPrivate
	}
	if !validAgentVisibility(visibility) {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"error": "visibility must be one of: private, restricted, public"})
		return
	}
	marker, err := s.loadPlatformAssistantMarker(r)
	if err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if marker != nil {
		if marker.AgentID != PlatformAssistantAgentID {
			jsonResponse(w, http.StatusConflict, map[string]any{"error": "platform assistant marker points to a different agent"})
			return
		}
		rec, err := s.dataStore.GetAgent(r.Context(), PlatformAssistantAgentID)
		if err != nil || rec == nil {
			jsonResponse(w, http.StatusConflict, map[string]any{"error": "platform assistant marker points to a missing agent"})
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{
			"agent":   s.platformAssistantResponse(r, rec),
			"created": false,
		})
		return
	}
	if rec, err := s.dataStore.GetAgent(r.Context(), PlatformAssistantAgentID); err == nil && rec != nil {
		jsonResponse(w, http.StatusConflict, map[string]any{"error": "fixed platform assistant agent id is already occupied"})
		return
	} else if err != nil && !errors.Is(err, store.ErrNotFound) {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	ownerID := s.platformAssistantOwnerID(r)
	rec := &store.AgentRecord{
		ID:         PlatformAssistantAgentID,
		UserID:     ownerID,
		Name:       defaultPlatformAssistantName,
		Visibility: visibility,
	}
	if err := s.dataStore.SaveAgent(r.Context(), rec); err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if err := s.savePlatformAssistantMarker(r, ownerID); err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	s.invalidateAgent(rec.ID)
	jsonResponse(w, http.StatusCreated, map[string]any{
		"agent":   s.platformAssistantResponse(r, rec),
		"created": true,
	})
}

func (s *Server) handlePatchPlatformAssistant(w http.ResponseWriter, r *http.Request) {
	if !s.requireWritable(w, r) {
		return
	}
	marker, err := s.loadPlatformAssistantMarker(r)
	if err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if marker == nil {
		jsonResponse(w, http.StatusNotFound, map[string]any{"error": "platform assistant is not initialized"})
		return
	}
	if marker.AgentID != PlatformAssistantAgentID {
		jsonResponse(w, http.StatusConflict, map[string]any{"error": "platform assistant marker points to a different agent"})
		return
	}
	rec, err := s.dataStore.GetAgent(r.Context(), PlatformAssistantAgentID)
	if err != nil || rec == nil {
		jsonResponse(w, http.StatusConflict, map[string]any{"error": "platform assistant marker points to a missing agent"})
		return
	}
	var req struct {
		Name        *string                     `json:"name,omitempty"`
		Description *string                     `json:"description,omitempty"`
		Visibility  *string                     `json:"visibility,omitempty"`
		ACL         []platformAssistantACLInput `json:"acl,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"error": "invalid request"})
		return
	}
	if req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if name == "" {
			jsonResponse(w, http.StatusBadRequest, map[string]any{"error": "name required"})
			return
		}
		rec.Name = name
	}
	if req.Description != nil {
		if rec.Config == nil {
			rec.Config = map[string]interface{}{}
		}
		desc := strings.TrimSpace(*req.Description)
		if desc == "" {
			delete(rec.Config, "description")
		} else {
			rec.Config["description"] = desc
		}
	}
	if req.Visibility != nil {
		visibility := strings.TrimSpace(*req.Visibility)
		if !validAgentVisibility(visibility) {
			jsonResponse(w, http.StatusBadRequest, map[string]any{"error": "visibility must be one of: private, restricted, public"})
			return
		}
		rec.Visibility = visibility
	}
	if req.ACL != nil {
		entries, ok := s.platformAssistantACLRecords(w, r, rec, req.ACL)
		if !ok {
			return
		}
		if err := s.dataStore.ReplaceAgentACL(r.Context(), rec.ID, entries); err != nil {
			jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
	}
	if err := s.dataStore.SaveAgent(r.Context(), rec); err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if err := s.savePlatformAssistantMarker(r, marker.CreatedBy); err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	s.invalidateAgent(rec.ID)
	rows, err := s.dataStore.ListAgentACL(r.Context(), rec.ID)
	if err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	jsonResponse(w, http.StatusOK, map[string]any{
		"agent": s.platformAssistantResponse(r, rec),
		"acl":   rows,
	})
}

func (s *Server) loadPlatformAssistantMarker(r *http.Request) (*platformAssistantMarker, error) {
	rec, err := s.dataStore.GetConfigByName(r.Context(), store.KindSetting, "", "", platformAssistantMarkerName)
	if err != nil || rec == nil {
		if errors.Is(err, store.ErrNotFound) || rec == nil {
			return nil, nil
		}
		return nil, err
	}
	var marker platformAssistantMarker
	if v, ok := rec.Data["agentId"].(string); ok {
		marker.AgentID = strings.TrimSpace(v)
	}
	if v, ok := rec.Data["createdBy"].(string); ok {
		marker.CreatedBy = strings.TrimSpace(v)
	}
	if v, ok := rec.Data["updatedAt"].(string); ok {
		marker.UpdatedAt = strings.TrimSpace(v)
	}
	return &marker, nil
}

func (s *Server) savePlatformAssistantMarker(r *http.Request, createdBy string) error {
	if strings.TrimSpace(createdBy) == "" {
		createdBy = s.platformAssistantOwnerID(r)
	}
	return scope.SaveSettingByScope(r.Context(), s.dataStore, scope.System, "", platformAssistantMarkerName, map[string]interface{}{
		"agentId":   PlatformAssistantAgentID,
		"createdBy": createdBy,
		"updatedAt": time.Now().UTC().Format(time.RFC3339),
	})
}

func (s *Server) platformAssistantOwnerID(r *http.Request) string {
	if ident, ok := auth.FromContext(r.Context()); ok && strings.TrimSpace(ident.UserID) != "" {
		return ident.UserID
	}
	return defaultPlatformAssistantUserID
}

func (s *Server) platformAssistantResponse(r *http.Request, rec *store.AgentRecord) map[string]any {
	desc, _ := rec.Config["description"].(string)
	return map[string]any{
		"id":          rec.ID,
		"name":        rec.Name,
		"description": desc,
		"userId":      rec.UserID,
		"role":        "owner",
		"model":       s.agentScopeModel(r, rec.ID),
		"avatarUrl":   "/api/agents/" + rec.ID + "/files/avatar.png",
		"createdAt":   rec.CreatedAt,
		"updatedAt":   rec.UpdatedAt,
		"visibility":  rec.Visibility,
		"isPublic":    rec.IsPublic,
	}
}

func (s *Server) platformAssistantACLRecords(w http.ResponseWriter, r *http.Request, rec *store.AgentRecord, acl []platformAssistantACLInput) ([]store.AgentACLRecord, bool) {
	entries := make([]store.AgentACLRecord, 0, len(acl))
	for _, in := range acl {
		pt := strings.TrimSpace(in.PrincipalType)
		pid := strings.TrimSpace(in.PrincipalID)
		if pt != store.AgentACLPrincipalUser && pt != store.AgentACLPrincipalGroup {
			jsonResponse(w, http.StatusBadRequest, map[string]any{"error": "principalType must be user or group"})
			return nil, false
		}
		if pid == "" {
			jsonResponse(w, http.StatusBadRequest, map[string]any{"error": "principalId required"})
			return nil, false
		}
		if pt == store.AgentACLPrincipalGroup {
			g, err := s.dataStore.GetGroup(r.Context(), pid)
			if err != nil || !canUseGroupInAgentACL(rec.UserID, g) {
				jsonResponse(w, http.StatusBadRequest, map[string]any{"error": "group not found"})
				return nil, false
			}
		}
		perm := strings.TrimSpace(in.Permission)
		if perm == "" {
			perm = store.AgentACLPermissionChat
		}
		if perm != store.AgentACLPermissionChat {
			jsonResponse(w, http.StatusBadRequest, map[string]any{"error": "permission must be chat"})
			return nil, false
		}
		entries = append(entries, store.AgentACLRecord{
			AgentID:         rec.ID,
			PrincipalType:   pt,
			PrincipalID:     pid,
			Permission:      perm,
			CreatedByUserID: s.platformAssistantOwnerID(r),
		})
	}
	return entries, true
}

func validAgentVisibility(v string) bool {
	switch v {
	case store.AgentVisibilityPrivate, store.AgentVisibilityRestricted, store.AgentVisibilityPublic:
		return true
	default:
		return false
	}
}

func isMarkedPlatformAssistant(ctxReq *http.Request, st store.Store, agentID string) bool {
	if agentID != PlatformAssistantAgentID || st == nil {
		return false
	}
	rec, err := st.GetConfigByName(ctxReq.Context(), store.KindSetting, "", "", platformAssistantMarkerName)
	if err != nil || rec == nil {
		return false
	}
	markerID, _ := rec.Data["agentId"].(string)
	return strings.TrimSpace(markerID) == PlatformAssistantAgentID
}
