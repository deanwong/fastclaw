package setup

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/store"
)

func (s *Server) handleListGroups(w http.ResponseWriter, r *http.Request) {
	uid := s.effectiveUserID(r)
	if uid == "" {
		jsonResponse(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
		return
	}
	rows, err := s.dataStore.ListGroups(r.Context(), uid)
	if err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	out := make([]map[string]any, 0, len(rows))
	for _, g := range rows {
		members, err := s.dataStore.ListGroupMembers(r.Context(), g.ID)
		if err != nil {
			jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		memberIDs := make([]string, 0, len(members))
		memberUsers := make([]map[string]any, 0, len(members))
		for _, m := range members {
			memberIDs = append(memberIDs, m.UserID)
			u, err := s.dataStore.GetUser(r.Context(), m.UserID)
			if err != nil {
				if errors.Is(err, store.ErrNotFound) {
					continue
				}
				jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
				return
			}
			if u != nil {
				memberUsers = append(memberUsers, map[string]any{
					"id":          u.ID,
					"username":    u.Username,
					"email":       u.Email,
					"displayName": u.DisplayName,
				})
			}
		}
		out = append(out, map[string]any{
			"id":          g.ID,
			"name":        g.Name,
			"userId":      g.UserID,
			"members":     memberIDs,
			"memberUsers": memberUsers,
			"createdAt":   g.CreatedAt,
			"updatedAt":   g.UpdatedAt,
		})
	}
	jsonResponse(w, http.StatusOK, map[string]any{"groups": out})
}

func (s *Server) handleCreateGroup(w http.ResponseWriter, r *http.Request) {
	if !s.requireWritable(w, r) {
		return
	}
	uid := s.effectiveUserID(r)
	var req struct {
		Name    string   `json:"name"`
		Members []string `json:"members,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"error": "invalid request"})
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"error": "name required"})
		return
	}
	now := time.Now().UTC()
	id, err := generateID("grp_")
	if err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	g := &store.GroupRecord{
		ID:        id,
		UserID:    uid,
		Name:      name,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := s.dataStore.SaveGroup(r.Context(), g); err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if err := s.saveGroupMembers(r, g.ID, req.Members); err != nil {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	jsonResponse(w, http.StatusOK, map[string]any{"group": g})
}

func (s *Server) handleUpdateGroup(w http.ResponseWriter, r *http.Request) {
	if !s.requireWritable(w, r) {
		return
	}
	g, ok := s.requireGroupOwner(w, r, r.PathValue("id"))
	if !ok {
		return
	}
	var req struct {
		Name    *string  `json:"name,omitempty"`
		Members []string `json:"members,omitempty"`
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
		g.Name = name
	}
	if err := s.dataStore.SaveGroup(r.Context(), g); err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if req.Members != nil {
		if err := s.saveGroupMembers(r, g.ID, req.Members); err != nil {
			jsonResponse(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	jsonResponse(w, http.StatusOK, map[string]any{"group": g})
}

func (s *Server) handleDeleteGroup(w http.ResponseWriter, r *http.Request) {
	if !s.requireWritable(w, r) {
		return
	}
	if _, ok := s.requireGroupOwner(w, r, r.PathValue("id")); !ok {
		return
	}
	if err := s.dataStore.DeleteGroup(r.Context(), r.PathValue("id")); err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	jsonResponse(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleGetAgentACL(w http.ResponseWriter, r *http.Request) {
	rec := s.requireAgentOwner(w, r, r.PathValue("id"))
	if rec == nil {
		return
	}
	rows, err := s.dataStore.ListAgentACL(r.Context(), rec.ID)
	if err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	jsonResponse(w, http.StatusOK, map[string]any{"acl": rows})
}

func (s *Server) handlePutAgentACL(w http.ResponseWriter, r *http.Request) {
	if !s.requireWritable(w, r) {
		return
	}
	rec := s.requireAgentOwner(w, r, r.PathValue("id"))
	if rec == nil {
		return
	}
	var req struct {
		Visibility *string `json:"visibility,omitempty"`
		Entries    []struct {
			PrincipalType string `json:"principalType"`
			PrincipalID   string `json:"principalId"`
			Permission    string `json:"permission,omitempty"`
		} `json:"entries"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"error": "invalid request"})
		return
	}
	if req.Visibility != nil {
		v := strings.TrimSpace(*req.Visibility)
		switch v {
		case store.AgentVisibilityPrivate, store.AgentVisibilityRestricted, store.AgentVisibilityPublic:
			rec.Visibility = v
		default:
			jsonResponse(w, http.StatusBadRequest, map[string]any{"error": "visibility must be one of: private, restricted, public"})
			return
		}
	}
	uid := s.effectiveUserID(r)
	entries := make([]store.AgentACLRecord, 0, len(req.Entries))
	for _, in := range req.Entries {
		pt := strings.TrimSpace(in.PrincipalType)
		pid := strings.TrimSpace(in.PrincipalID)
		if pt != store.AgentACLPrincipalUser && pt != store.AgentACLPrincipalGroup {
			jsonResponse(w, http.StatusBadRequest, map[string]any{"error": "principalType must be user or group"})
			return
		}
		if pid == "" {
			jsonResponse(w, http.StatusBadRequest, map[string]any{"error": "principalId required"})
			return
		}
		if pt == store.AgentACLPrincipalGroup {
			g, err := s.dataStore.GetGroup(r.Context(), pid)
			if err != nil || g == nil || g.UserID != rec.UserID {
				jsonResponse(w, http.StatusBadRequest, map[string]any{"error": "group not found"})
				return
			}
		}
		perm := strings.TrimSpace(in.Permission)
		if perm == "" {
			perm = store.AgentACLPermissionChat
		}
		if perm != store.AgentACLPermissionChat {
			jsonResponse(w, http.StatusBadRequest, map[string]any{"error": "permission must be chat"})
			return
		}
		entries = append(entries, store.AgentACLRecord{
			AgentID:         rec.ID,
			PrincipalType:   pt,
			PrincipalID:     pid,
			Permission:      perm,
			CreatedByUserID: uid,
		})
	}
	if err := s.dataStore.ReplaceAgentACL(r.Context(), rec.ID, entries); err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if err := s.dataStore.SaveAgent(r.Context(), rec); err != nil {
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
		"visibility": rec.Visibility,
		"acl":        rows,
	})
}

func (s *Server) requireGroupOwner(w http.ResponseWriter, r *http.Request, groupID string) (*store.GroupRecord, bool) {
	g, err := s.dataStore.GetGroup(r.Context(), groupID)
	if err != nil || g == nil {
		jsonResponse(w, http.StatusNotFound, map[string]any{"error": "group not found"})
		return nil, false
	}
	if g.UserID != s.effectiveUserID(r) {
		jsonResponse(w, http.StatusForbidden, map[string]any{"error": "not your group"})
		return nil, false
	}
	return g, true
}

func (s *Server) saveGroupMembers(r *http.Request, groupID string, userIDs []string) error {
	seen := map[string]bool{}
	members := make([]store.GroupMemberRecord, 0, len(userIDs))
	for _, id := range userIDs {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		u, err := s.dataStore.GetUser(r.Context(), id)
		if err != nil || u == nil {
			return err
		}
		members = append(members, store.GroupMemberRecord{
			GroupID: groupID,
			UserID:  id,
			Role:    "member",
		})
	}
	return s.dataStore.SetGroupMembers(r.Context(), groupID, members)
}
