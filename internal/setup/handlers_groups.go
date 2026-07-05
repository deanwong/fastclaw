package setup

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/auth"
	"github.com/fastclaw-ai/fastclaw/internal/store"
)

const (
	defaultGroupsLimit = 20
	maxGroupsLimit     = 100
)

func (s *Server) handleListGroups(w http.ResponseWriter, r *http.Request) {
	uid := s.effectiveUserID(r)
	if uid == "" {
		jsonResponse(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
		return
	}
	scope := normalizeGroupScopeFilter(r.URL.Query().Get("scope"))
	if scope == "" {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"error": "scope must be all, user, or system"})
		return
	}
	limit, offset, ok := parsePagingQuery(w, r, defaultGroupsLimit, maxGroupsLimit)
	if !ok {
		return
	}
	rows, total, err := s.dataStore.ListGroupsPage(r.Context(), uid, store.GroupListQuery{
		Scope:  scope,
		Query:  strings.TrimSpace(r.URL.Query().Get("q")),
		Limit:  limit,
		Offset: offset,
	})
	if err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	jsonResponse(w, http.StatusOK, map[string]any{
		"groups":  rows,
		"total":   total,
		"limit":   limit,
		"offset":  offset,
		"hasMore": offset+len(rows) < total,
	})
}

func (s *Server) handleSearchGroupOptions(w http.ResponseWriter, r *http.Request) {
	uid := s.effectiveUserID(r)
	if uid == "" {
		jsonResponse(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
		return
	}
	scope := normalizeGroupScopeFilter(r.URL.Query().Get("scope"))
	if scope == "" {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"error": "scope must be all, user, or system"})
		return
	}
	rows, err := s.dataStore.SearchGroupOptions(r.Context(), uid, store.GroupOptionsQuery{
		Scope: scope,
		Query: strings.TrimSpace(r.URL.Query().Get("q")),
		Limit: limitFromQuery(r),
	})
	if err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	jsonResponse(w, http.StatusOK, map[string]any{"groups": rows})
}

func (s *Server) handleGetGroup(w http.ResponseWriter, r *http.Request) {
	uid := s.effectiveUserID(r)
	if uid == "" {
		jsonResponse(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
		return
	}
	detail, err := s.dataStore.GetGroupDetail(r.Context(), uid, r.PathValue("id"))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			jsonResponse(w, http.StatusNotFound, map[string]any{"error": "group not found"})
			return
		}
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	users, err := s.dataStore.ListUsersByIDs(r.Context(), detail.Members)
	if err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	byID := make(map[string]store.UserRecord, len(users))
	for _, user := range users {
		byID[user.ID] = user
	}
	memberUsers := make([]map[string]any, 0, len(detail.Members))
	for _, id := range detail.Members {
		user, ok := byID[id]
		if !ok {
			continue
		}
		memberUsers = append(memberUsers, map[string]any{
			"id":          user.ID,
			"username":    user.Username,
			"email":       user.Email,
			"displayName": user.DisplayName,
		})
	}
	jsonResponse(w, http.StatusOK, map[string]any{
		"group": map[string]any{
			"id":          detail.ID,
			"scope":       detail.Scope,
			"userId":      detail.UserID,
			"name":        detail.Name,
			"members":     detail.Members,
			"memberUsers": memberUsers,
			"memberCount": detail.MemberCount,
			"createdAt":   detail.CreatedAt,
			"updatedAt":   detail.UpdatedAt,
		},
	})
}

func (s *Server) handleCreateGroup(w http.ResponseWriter, r *http.Request) {
	if !s.requireWritable(w, r) {
		return
	}
	uid := s.effectiveUserID(r)
	var req struct {
		Scope   string   `json:"scope,omitempty"`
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
	groupScope := normalizeGroupScope(req.Scope)
	if groupScope == "" {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"error": "scope must be user or system"})
		return
	}
	if groupScope == store.GroupScopeSystem && !s.callerCanManageSystemGroups(r) {
		jsonResponse(w, http.StatusForbidden, map[string]any{"error": "super_admin required to manage system groups"})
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
		Scope:     groupScope,
		UserID:    uid,
		Name:      name,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if groupScope == store.GroupScopeSystem {
		g.UserID = ""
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
	g, ok := s.requireGroupMutable(w, r, r.PathValue("id"))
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
	if _, ok := s.requireGroupMutable(w, r, r.PathValue("id")); !ok {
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
			if err != nil || !canUseGroupInAgentACL(rec.UserID, g) {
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

func (s *Server) requireGroupMutable(w http.ResponseWriter, r *http.Request, groupID string) (*store.GroupRecord, bool) {
	g, err := s.dataStore.GetGroup(r.Context(), groupID)
	if err != nil || g == nil {
		jsonResponse(w, http.StatusNotFound, map[string]any{"error": "group not found"})
		return nil, false
	}
	switch normalizeGroupScope(g.Scope) {
	case store.GroupScopeSystem:
		if !s.callerCanManageSystemGroups(r) {
			jsonResponse(w, http.StatusForbidden, map[string]any{"error": "super_admin required to manage system groups"})
			return nil, false
		}
		return g, true
	case store.GroupScopeUser:
		if g.UserID != s.effectiveUserID(r) {
			jsonResponse(w, http.StatusForbidden, map[string]any{"error": "not your group"})
			return nil, false
		}
		return g, true
	default:
		jsonResponse(w, http.StatusBadRequest, map[string]any{"error": "invalid group scope"})
		return nil, false
	}
}

func (s *Server) callerCanManageSystemGroups(r *http.Request) bool {
	ident, ok := auth.FromContext(r.Context())
	return ok && ident.CanAdminPlatform()
}

func normalizeGroupScope(scope string) string {
	switch strings.TrimSpace(scope) {
	case "", store.GroupScopeUser:
		return store.GroupScopeUser
	case store.GroupScopeSystem:
		return store.GroupScopeSystem
	default:
		return ""
	}
}

func normalizeGroupScopeFilter(scope string) string {
	switch strings.TrimSpace(scope) {
	case "", "all":
		return "all"
	case store.GroupScopeUser:
		return store.GroupScopeUser
	case store.GroupScopeSystem:
		return store.GroupScopeSystem
	default:
		return ""
	}
}

func canUseGroupInAgentACL(agentOwnerID string, g *store.GroupRecord) bool {
	if g == nil {
		return false
	}
	switch normalizeGroupScope(g.Scope) {
	case store.GroupScopeSystem:
		return true
	case store.GroupScopeUser:
		return g.UserID == agentOwnerID
	default:
		return false
	}
}

func (s *Server) saveGroupMembers(r *http.Request, groupID string, userIDs []string) error {
	userIDs = slices.Clip(userIDs)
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
