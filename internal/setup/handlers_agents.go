package setup

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/agent/tools"
	"github.com/fastclaw-ai/fastclaw/internal/auth"
	"github.com/fastclaw-ai/fastclaw/internal/buildinfo"
	"github.com/fastclaw-ai/fastclaw/internal/config"
	"github.com/fastclaw-ai/fastclaw/internal/scope"
	"github.com/fastclaw-ai/fastclaw/internal/skills"
	"github.com/fastclaw-ai/fastclaw/internal/store"
	"github.com/fastclaw-ai/fastclaw/internal/users"
	"github.com/fastclaw-ai/fastclaw/internal/workspace"
)

// agentShareModelConfig reports whether the agent's owner has opted to
// share their model + provider configuration with chatters. Default
// true: when the key is absent from rec.Config, sharing is on. Owners
// explicitly opt OUT by writing `false`. Centralised here so the API
// layer, the runtime overlay gate (EnsureAgent), and the listProviders
// auth relaxation read the flag with one consistent default.
func agentShareModelConfig(rec *store.AgentRecord) bool {
	if rec == nil {
		return true
	}
	v, ok := rec.Config["shareModelConfig"].(bool)
	if !ok {
		return true
	}
	return v
}

// agentScopeModel reads the per-agent model override from the configs
// table — the kind=setting, scope=agent row that supersedes the
// system/user defaults when set.
func (s *Server) agentScopeModel(r *http.Request, agentID string) string {
	rec, err := s.dataStore.GetConfigByName(r.Context(), store.KindSetting, "", agentID, "agents.defaults")
	if err != nil || rec == nil {
		return ""
	}
	if v, ok := rec.Data["model"].(string); ok {
		return v
	}
	return ""
}

// saveAgentScopeModel upserts (model="") or deletes (model=="") the
// agent-scope agents.defaults row.
func (s *Server) saveAgentScopeModel(r *http.Request, agentID, model string) error {
	model = strings.TrimSpace(model)
	if model == "" {
		return scope.SaveSettingByScope(r.Context(), s.dataStore, scope.Agent, agentID, "agents.defaults", nil)
	}
	return scope.SaveSettingByScope(r.Context(), s.dataStore, scope.Agent, agentID, "agents.defaults", map[string]interface{}{"model": model})
}

// agentScopeDefaultsRead returns the current agent-scope agents.defaults
// row data, or an empty map if the row doesn't exist yet. Callers use
// this as the base for merge-aware patches (read-modify-write) so a
// single PATCH that touches one field doesn't clobber the rest.
func (s *Server) agentScopeDefaultsRead(r *http.Request, agentID string) map[string]interface{} {
	rec, err := s.dataStore.GetConfigByName(r.Context(), store.KindSetting, "", agentID, "agents.defaults")
	if err != nil || rec == nil || rec.Data == nil {
		return map[string]interface{}{}
	}
	// Copy so callers mutating the result don't accidentally write
	// back through the cached store object.
	out := make(map[string]interface{}, len(rec.Data))
	for k, v := range rec.Data {
		out[k] = v
	}
	return out
}

// applyAgentScopeDefaultsPatch merges patch into the current
// agents.defaults row and writes the result. Keys whose value is nil are
// DELETED from the row (the caller's signal for "clear this override").
// A row that ends up empty is removed entirely so MergedAgentConfig
// falls all the way back to system/user defaults.
func (s *Server) applyAgentScopeDefaultsPatch(r *http.Request, agentID string, patch map[string]interface{}) error {
	if len(patch) == 0 {
		return nil
	}
	data := s.agentScopeDefaultsRead(r, agentID)
	for k, v := range patch {
		if v == nil {
			delete(data, k)
			continue
		}
		data[k] = v
	}
	if len(data) == 0 {
		return scope.SaveSettingByScope(r.Context(), s.dataStore, scope.Agent, agentID, "agents.defaults", nil)
	}
	return scope.SaveSettingByScope(r.Context(), s.dataStore, scope.Agent, agentID, "agents.defaults", data)
}

// applyAgentScopePluginsPatch merges per-agent plugin enable
// overrides into the (scope=agent, name=plugins.enabled) row.
//
// patch keys whose value is true/false are written; the rest of the
// row is preserved (so a UI toggle for one plugin doesn't clobber
// overrides for sibling plugins). When reset is true, the entire row
// is dropped — agent falls back to system-wide plugin enable state.
func (s *Server) applyAgentScopePluginsPatch(r *http.Request, agentID string, patch map[string]bool, reset bool) error {
	if reset {
		return scope.SaveSettingByScope(r.Context(), s.dataStore, scope.Agent, agentID, "plugins.enabled", nil)
	}
	if len(patch) == 0 {
		return nil
	}
	data := map[string]interface{}{}
	if rec, err := s.dataStore.GetConfigByName(r.Context(), store.KindSetting, "", agentID, "plugins.enabled"); err == nil && rec != nil {
		for k, v := range rec.Data {
			data[k] = v
		}
	}
	for k, v := range patch {
		data[k] = v
	}
	return scope.SaveSettingByScope(r.Context(), s.dataStore, scope.Agent, agentID, "plugins.enabled", data)
}

// agentScopeSplitReplies reads the per-agent multi-bubble override.
// Returns nil when absent — nil is treated as false by every runtime
// consumer, so the distinction only matters for the GET response (the
// dashboard could choose to render "unset" differently from "off", but
// today the Switch renders both as off and that's fine).
func (s *Server) agentScopeSplitReplies(r *http.Request, agentID string) *bool {
	rec, err := s.dataStore.GetConfigByName(r.Context(), store.KindSetting, "", agentID, "agents.defaults")
	if err != nil || rec == nil {
		return nil
	}
	v, ok := rec.Data["splitReplies"].(bool)
	if !ok {
		return nil
	}
	return &v
}

// agentScopePromptMode reads the per-agent promptMode override.
func (s *Server) agentScopePromptMode(r *http.Request, agentID string) string {
	rec, err := s.dataStore.GetConfigByName(r.Context(), store.KindSetting, "", agentID, "agents.defaults")
	if err != nil || rec == nil {
		return ""
	}
	if v, ok := rec.Data["promptMode"].(string); ok {
		return v
	}
	return ""
}

// agentScopePlugins reads the per-agent plugin enable overlay. Returns
// nil when no row exists. Keyed pluginID → bool; missing keys fall
// through to the system-wide plugin entry's enabled state.
func (s *Server) agentScopePlugins(r *http.Request, agentID string) map[string]bool {
	rec, err := s.dataStore.GetConfigByName(r.Context(), store.KindSetting, "", agentID, "plugins.enabled")
	if err != nil || rec == nil {
		return nil
	}
	out := make(map[string]bool, len(rec.Data))
	for k, v := range rec.Data {
		if b, ok := v.(bool); ok {
			out[k] = b
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// agentScopeAutoPersist reads the per-agent autoPersist override.
// Returns nil when absent — same convention as agentScopeSplitReplies.
// Drives the runPostTurn AutoPersistMemory pass (LLM-distilled writes to
// USER.md / MEMORY.md) which is the only chatter-memory persistence
// path in chatbot mode.
func (s *Server) agentScopeAutoPersist(r *http.Request, agentID string) *bool {
	rec, err := s.dataStore.GetConfigByName(r.Context(), store.KindSetting, "", agentID, "agents.defaults")
	if err != nil || rec == nil {
		return nil
	}
	v, ok := rec.Data["autoPersist"].(bool)
	if !ok {
		return nil
	}
	return &v
}

// effectiveUserID returns the resolved user_id for the request: the
// caller's own id, or — for super_admin in actAs mode — the impersonated
// user's id.
func (s *Server) effectiveUserID(r *http.Request) string {
	ident, ok := auth.FromContext(r.Context())
	if !ok {
		return ""
	}
	return ident.EffectiveUserID()
}

// requireWritable returns true if the caller may mutate, writing a 4xx
// response and false otherwise.
func (s *Server) requireWritable(w http.ResponseWriter, r *http.Request) bool {
	ident, ok := auth.FromContext(r.Context())
	if !ok {
		jsonResponse(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "unauthorized"})
		return false
	}
	if ident.ReadOnly() {
		jsonResponse(w, http.StatusForbidden, map[string]any{"ok": false, "error": "read-only"})
		return false
	}
	return true
}

func (s *Server) handleListAgents(w http.ResponseWriter, r *http.Request) {
	uid := s.effectiveUserID(r)
	if uid == "" {
		jsonResponse(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
		return
	}
	// ?all=true is the cross-tenant view (replaces /api/admin/agents).
	// Admin-only — for the platform-wide "Agents" admin page that
	// joins owner usernames in.
	if r.URL.Query().Get("all") == "true" {
		ident, _ := auth.FromContext(r.Context())
		if !ident.CanAdminPlatform() {
			jsonResponse(w, http.StatusForbidden, map[string]any{"error": "all=true requires admin"})
			return
		}
		s.respondAllAgents(w, r)
		return
	}
	owned, err := s.dataStore.ListAgents(r.Context(), uid)
	if err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	out := make([]map[string]any, 0, len(owned))
	for _, ar := range owned {
		desc, _ := ar.Config["description"].(string)
		out = append(out, map[string]any{
			"id":          ar.ID,
			"name":        ar.Name,
			"description": desc,
			"model":       s.agentScopeModel(r, ar.ID),
			"avatarUrl":   "/api/agents/" + ar.ID + "/files/avatar.png",
			"createdAt":   ar.CreatedAt,
			"userId":      ar.UserID,
			"role":        "owner",
			"visibility":  ar.Visibility,
			"isPublic":    ar.IsPublic,
		})
	}
	jsonResponse(w, http.StatusOK, map[string]any{"agents": out})
}

type createAgentRequest struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Model       string `json:"model,omitempty"`
}

func (s *Server) handleCreateAgent(w http.ResponseWriter, r *http.Request) {
	if !s.requireWritable(w, r) {
		return
	}
	ident, _ := auth.FromContext(r.Context())
	if !ident.CanCreateAgent() {
		jsonResponse(w, http.StatusForbidden, map[string]any{"error": "type=agent api keys cannot create agents"})
		return
	}
	uid := s.effectiveUserID(r)
	var req createAgentRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if req.Name == "" {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"error": "name required"})
		return
	}
	// Enforce per-user agent quota. -1 = unlimited (default), 0 = no
	// self-creation (single-tenant customers — admin provisions for
	// them via POST /api/users/{id}/agents under admin caller),
	// N>0 = max N owned at once. Admin path bypasses this check.
	if u, err := s.dataStore.GetUser(r.Context(), uid); err == nil && u != nil && u.AgentQuota >= 0 {
		owned, err := s.dataStore.ListAgents(r.Context(), uid)
		if err != nil {
			jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		if int64(len(owned)) >= u.AgentQuota {
			jsonResponse(w, http.StatusForbidden, map[string]any{
				"error": fmt.Sprintf("agent quota reached (%d) — contact your admin to provision more", u.AgentQuota),
			})
			return
		}
	}
	id, err := generateID("agt_")
	if err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	rec := &store.AgentRecord{
		ID:     id,
		UserID: uid,
		Name:   req.Name,
	}
	if req.Description != "" {
		// Description lives in the agents.config JSON blob — keeps the
		// schema stable while still surfacing through GetAgentConfig and
		// the agents.config namespace settings overlay.
		rec.Config = map[string]interface{}{"description": req.Description}
	}
	if err := s.dataStore.SaveAgent(r.Context(), rec); err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if req.Model != "" {
		if err := s.saveAgentScopeModel(r, id, req.Model); err != nil {
			jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
	}
	s.invalidateUser(uid)
	jsonResponse(w, http.StatusCreated, map[string]any{
		"agent": map[string]any{
			"id":     rec.ID,
			"userId": rec.UserID,
			"name":   rec.Name,
			"model":  req.Model,
			"config": rec.Config,
		},
	})
}

// requireUserOrAdmin gates the /api/users/{id}/* nested routes:
//   - any caller may operate on themselves (pathUserID == ident.UserID)
//   - super_admin / type=admin apikey may operate on any user
//
// Returns true on success; on failure writes a 401/403 and returns false.
// Callers should still validate that the path user actually exists when
// the operation depends on it.
func (s *Server) requireUserOrAdmin(w http.ResponseWriter, r *http.Request, pathUserID string) bool {
	ident, ok := auth.FromContext(r.Context())
	if !ok {
		jsonResponse(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
		return false
	}
	if pathUserID == "" {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"error": "user id required"})
		return false
	}
	if pathUserID == ident.EffectiveUserID() {
		return true
	}
	if ident.CanAdminPlatform() {
		return true
	}
	jsonResponse(w, http.StatusForbidden, map[string]any{"error": "forbidden"})
	return false
}

// requireAgentOwner returns the agent record if the caller owns it (or is
// super_admin), otherwise writes a 403/404 and returns nil.
func (s *Server) requireAgentOwner(w http.ResponseWriter, r *http.Request, agentID string) *store.AgentRecord {
	uid := s.effectiveUserID(r)
	rec, err := s.dataStore.GetAgent(r.Context(), agentID)
	if err != nil || rec == nil {
		jsonResponse(w, http.StatusNotFound, map[string]any{"error": "not found"})
		return nil
	}
	ident, _ := auth.FromContext(r.Context())
	if rec.UserID != uid && ident.Role != users.RoleSuperAdmin {
		jsonResponse(w, http.StatusForbidden, map[string]any{"error": "not your agent"})
		return nil
	}
	return rec
}

func (s *Server) canReadAgentRecord(r *http.Request, rec *store.AgentRecord) bool {
	if rec == nil {
		return false
	}
	uid := s.effectiveUserID(r)
	ident, _ := auth.FromContext(r.Context())
	if rec.UserID == uid || ident.Role == users.RoleSuperAdmin {
		return true
	}
	if ident.AuthMethod == "apikey" && ident.CanAccessAgent(rec.ID) {
		return true
	}
	if uid == "" {
		return false
	}
	switch rec.Visibility {
	case store.AgentVisibilityPublic:
		return true
	case store.AgentVisibilityRestricted:
		if s.dataStore == nil {
			return false
		}
		ok, err := s.dataStore.UserCanAccessAgentACL(r.Context(), rec.ID, uid)
		return err == nil && ok
	default:
		return false
	}
}

// requireAgentReadable allows access when the caller is the owner, a
// super_admin, holds an apikey-ACL grant (CanAccessAgent), OR the
// agent is marked public and the caller is at least an authenticated
// session. Public agents are link-shared: any signed-in user who hits
// the URL can chat under their own user_id namespace, while the
// agent's identity (SOUL/IDENTITY/skills) is reused from the owner's
// row. This is the same gate /api/chat/history uses, so app_user
// requests proxied through an integration with X-Fastclaw-End-User
// can read artifacts for sessions they own without 403'ing on the
// strict ownership check.
// callerOwnsAgent returns true when the caller is the agent's owner, a
// super_admin, or an apikey explicitly scoped to the agent. Unlike
// requireAgentReadable this does NOT grant public-agent readers — used
// by file-scope code that needs to distinguish "browse everything"
// (owner) from "scope to your own session" (foreign caller on a public
// agent). Failures are silent: caller decides how to respond.
func (s *Server) callerOwnsAgent(r *http.Request, agentID string) bool {
	rec, err := s.dataStore.GetAgent(r.Context(), agentID)
	if err != nil || rec == nil {
		return false
	}
	uid := s.effectiveUserID(r)
	ident, _ := auth.FromContext(r.Context())
	if rec.UserID == uid || ident.Role == users.RoleSuperAdmin {
		return true
	}
	if ident.AuthMethod == "apikey" && ident.CanAccessAgent(agentID) {
		return true
	}
	return false
}

func (s *Server) requireAgentReadable(w http.ResponseWriter, r *http.Request, agentID string) bool {
	rec, err := s.dataStore.GetAgent(r.Context(), agentID)
	if err != nil || rec == nil {
		jsonResponse(w, http.StatusNotFound, map[string]any{"error": "not found"})
		return false
	}
	if s.canReadAgentRecord(r, rec) {
		return true
	}
	jsonResponse(w, http.StatusForbidden, map[string]any{"error": "not your agent"})
	return false
}

func (s *Server) handleUpdateAgent(w http.ResponseWriter, r *http.Request) {
	if !s.requireWritable(w, r) {
		return
	}
	id := r.PathValue("id")
	rec := s.requireAgentOwner(w, r, id)
	if rec == nil {
		return
	}
	var req struct {
		Name             string  `json:"name,omitempty"`
		Description      *string `json:"description,omitempty"` // ptr so empty-string clears it
		Model            *string `json:"model,omitempty"`       // ptr so empty-string clears the agent-scope override
		IsPublic         *bool   `json:"isPublic,omitempty"`    // ptr so caller can leave it unchanged
		Visibility       *string `json:"visibility,omitempty"`
		ShareModelConfig *bool   `json:"shareModelConfig,omitempty"`
		// PromptMode is a ptr so the caller can distinguish "leave
		// unchanged" (omitted / null) from "clear override" (empty
		// string). Allowed string values: "agent" | "chatbot" |
		// "customize" — empty falls back to system default ("agent").
		// PromptMode also drives the built-in tool surface; there is
		// no separate allowlist field by design (extend via plugins).
		PromptMode *string `json:"promptMode,omitempty"`
		// SplitReplies per-agent override: nil = leave unchanged,
		// non-nil pointer-to-bool = set explicit value (true/false).
		// Distinct from "clear" which is a separate signal — the
		// dashboard sends `splitRepliesReset: true` to delete
		// the override and fall back to system default.
		SplitReplies      *bool `json:"splitReplies,omitempty"`
		SplitRepliesReset bool  `json:"splitRepliesReset,omitempty"`
		// AutoPersist per-agent override — same semantics as SplitReplies.
		// `autoPersistReset:true` clears the override and falls back to
		// system default (currently effectively disabled).
		AutoPersist      *bool `json:"autoPersist,omitempty"`
		AutoPersistReset bool  `json:"autoPersistReset,omitempty"`
		// Plugins per-agent enable overlay. Keys are plugin IDs, values
		// are bool. Patch semantics: only the keys present in this map
		// get written; other keys in the existing row are preserved.
		// To clear all overrides for this agent, send pluginsReset:true.
		Plugins      map[string]bool `json:"plugins,omitempty"`
		PluginsReset bool            `json:"pluginsReset,omitempty"`
		// MCP servers are stored in agents.config with whole-map replace
		// semantics. Pointer distinguishes "omitted" from an explicit {}
		// clear request.
		MCPServers      *map[string]config.MCPServerConfig `json:"mcpServers,omitempty"`
		MCPServersReset bool                               `json:"mcpServersReset,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if req.Name != "" {
		rec.Name = req.Name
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
	if req.IsPublic != nil {
		if *req.IsPublic {
			rec.Visibility = store.AgentVisibilityPublic
		} else {
			rec.Visibility = store.AgentVisibilityPrivate
		}
	}
	if req.Visibility != nil {
		switch strings.TrimSpace(*req.Visibility) {
		case store.AgentVisibilityPrivate, store.AgentVisibilityRestricted, store.AgentVisibilityPublic:
			rec.Visibility = strings.TrimSpace(*req.Visibility)
		default:
			jsonResponse(w, http.StatusBadRequest, map[string]any{"error": "visibility must be one of: private, restricted, public"})
			return
		}
	}
	// shareModelConfig controls whether a chatter using this agent
	// inherits the owner's model + provider configuration. Default
	// true: sharing is on unless the owner explicitly opts out.
	// Encoding: absent key = on (the new-agent default), explicit
	// `false` = opt-out. We never store `true` — storing absence for
	// the default keeps existing rows minimal and means a future
	// default flip needs only one place to change (agentShareModelConfig
	// above). Stored in the agent's config blob so we don't need a
	// schema migration; runtime reads it back in EnsureAgent to gate
	// the owner-fallback + agent-scope overlays.
	if req.ShareModelConfig != nil {
		if rec.Config == nil {
			rec.Config = map[string]interface{}{}
		}
		if *req.ShareModelConfig {
			delete(rec.Config, "shareModelConfig")
		} else {
			rec.Config["shareModelConfig"] = false
		}
	}
	if req.MCPServersReset || req.MCPServers != nil {
		if rec.Config == nil {
			rec.Config = map[string]interface{}{}
		}
		if req.MCPServersReset || req.MCPServers == nil || len(*req.MCPServers) == 0 {
			delete(rec.Config, "mcpServers")
		} else {
			rec.Config["mcpServers"] = *req.MCPServers
		}
	}
	if err := s.dataStore.SaveAgent(r.Context(), rec); err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	// Per-agent defaults live in one configs row (kind=setting, scope=agent,
	// namespace=agents.defaults). Collect every field the caller touched
	// into a single merge-aware patch so e.g. updating promptMode doesn't
	// clobber an existing model override and vice versa. nil pointer =
	// caller didn't touch the field; ptr-to-empty = "clear this override".
	defaultsPatch := map[string]interface{}{}
	if req.Model != nil {
		m := strings.TrimSpace(*req.Model)
		if m == "" {
			defaultsPatch["model"] = nil
		} else {
			defaultsPatch["model"] = m
		}
	}
	if req.PromptMode != nil {
		pm := strings.TrimSpace(*req.PromptMode)
		// Allow only the documented values plus empty (= clear).
		// Anything else is a 400 — silently coercing to "agent" would
		// mask typos from the dashboard or CLI.
		switch pm {
		case "":
			defaultsPatch["promptMode"] = nil
		case config.PromptModeAgent, config.PromptModeChatbot, config.PromptModeCustomize:
			defaultsPatch["promptMode"] = pm
		default:
			jsonResponse(w, http.StatusBadRequest, map[string]any{"error": "promptMode must be one of: agent, chatbot, customize"})
			return
		}
	}
	if req.SplitRepliesReset {
		// Reset wins over set in the same request — the dashboard's
		// "Inherit" pill writes this flag.
		defaultsPatch["splitReplies"] = nil
	} else if req.SplitReplies != nil {
		defaultsPatch["splitReplies"] = *req.SplitReplies
	}
	if req.AutoPersistReset {
		defaultsPatch["autoPersist"] = nil
	} else if req.AutoPersist != nil {
		defaultsPatch["autoPersist"] = *req.AutoPersist
	}
	if err := s.applyAgentScopeDefaultsPatch(r, rec.ID, defaultsPatch); err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	// Plugins-enabled overlay: separate config row (scope=agent,
	// name=plugins.enabled), so doesn't go through the agents.defaults
	// patch path. Reset clears the row entirely; otherwise we merge
	// the incoming map keys into the existing data.
	if req.PluginsReset || req.Plugins != nil {
		if err := s.applyAgentScopePluginsPatch(r, rec.ID, req.Plugins, req.PluginsReset); err != nil {
			jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
	}
	// invalidateAgent (not invalidateUser) so super_admin / public-link
	// viewers / apikey callers that lazy-attached this agent into their
	// own UserSpace also drop their stale rc.Model — without this they
	// keep firing the previous model until the 30-min idle eviction.
	s.invalidateAgent(rec.ID)
	share := agentShareModelConfig(rec)
	jsonResponse(w, http.StatusOK, map[string]any{
		"agent": map[string]any{
			"id":               rec.ID,
			"userId":           rec.UserID,
			"name":             rec.Name,
			"model":            s.agentScopeModel(r, rec.ID),
			"promptMode":       s.agentScopePromptMode(r, rec.ID),
			"splitReplies":     s.agentScopeSplitReplies(r, rec.ID),
			"autoPersist":      s.agentScopeAutoPersist(r, rec.ID),
			"plugins":          s.agentScopePlugins(r, rec.ID),
			"config":           rec.Config,
			"visibility":       rec.Visibility,
			"isPublic":         rec.IsPublic,
			"shareModelConfig": share,
		},
	})
}

// handleGetAgent returns the basic AgentRecord (id, name, description,
// userId) for one agent. Used by the chat header / sidebar switcher to
// resolve a display name. Permission is read-level — owner, super_admin,
// or any grantee of a sharing record.
func (s *Server) handleGetAgent(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !s.requireAgentReadable(w, r, id) {
		return
	}
	rec, err := s.dataStore.GetAgent(r.Context(), id)
	if err != nil || rec == nil {
		jsonResponse(w, http.StatusNotFound, map[string]any{"error": "not found"})
		return
	}
	desc, _ := rec.Config["description"].(string)
	share := agentShareModelConfig(rec)
	uid := s.effectiveUserID(r)
	role := "owner"
	if rec.UserID != uid {
		role = "viewer"
	}
	jsonResponse(w, http.StatusOK, map[string]any{
		"agent": map[string]any{
			"id":               rec.ID,
			"name":             rec.Name,
			"description":      desc,
			"userId":           rec.UserID,
			"role":             role,
			"model":            s.agentScopeModel(r, rec.ID),
			"promptMode":       s.agentScopePromptMode(r, rec.ID),
			"splitReplies":     s.agentScopeSplitReplies(r, rec.ID),
			"autoPersist":      s.agentScopeAutoPersist(r, rec.ID),
			"plugins":          s.agentScopePlugins(r, rec.ID),
			"avatarUrl":        "/api/agents/" + rec.ID + "/files/avatar.png",
			"createdAt":        rec.CreatedAt,
			"visibility":       rec.Visibility,
			"isPublic":         rec.IsPublic,
			"shareModelConfig": share,
		},
	})
}

func (s *Server) handleGetAgentConfig(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	rec := s.requireAgentOwner(w, r, id)
	if rec == nil {
		return
	}
	cfg := config.AgentFileConfig{}
	if len(rec.Config) > 0 {
		blob, _ := json.Marshal(rec.Config)
		_ = json.Unmarshal(blob, &cfg)
	}
	jsonResponse(w, http.StatusOK, cfg)
}

func (s *Server) handleDeleteAgent(w http.ResponseWriter, r *http.Request) {
	if !s.requireWritable(w, r) {
		return
	}
	id := r.PathValue("id")
	rec := s.requireAgentOwner(w, r, id)
	if rec == nil {
		return
	}
	if err := s.dataStore.DeleteAgent(r.Context(), id); err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	// Drop the agent from every cached UserSpace, not just the owner's,
	// so foreign callers stop resolving the now-deleted agent through
	// EnsureAgent's lazy-attach path.
	s.invalidateAgent(rec.ID)
	jsonResponse(w, http.StatusOK, map[string]any{"ok": true})
}

// Agent identity / memory files — all live in agent_files, agent-scoped.
// Two classes:
//
//   - identity files (agentIdentityFiles below) are the canonical "shared
//     template" for the agent. They live under a single row keyed by the
//     agent owner's user_id — so admin provisioning, the owner's edits,
//     and the agent's own BOOTSTRAP-flow write_file calls all converge on
//     the same row. Mirrors handlers_admin.forkAgentFiles and
//     internal/agent/tools.identityFiles; keep these three lists in sync.
//
//   - per-user files (USER.md, MEMORY.md) are state that genuinely
//     differs per chatter. They're keyed by the caller's effective
//     user_id; a non-owner caller can author their own override and the
//     read path falls back to the owner's row when none exists.
//
// Filename allowlist gates which files this endpoint can touch at all;
// agent-runtime tool calls go through the workspace store instead.
var agentSystemFileAllowlist = map[string]bool{
	"SOUL.md": true, "IDENTITY.md": true, "AGENTS.md": true,
	"BOOTSTRAP.md": true, "TOOLS.md": true, "MEMORY.md": true,
	"HEARTBEAT.md": true, "USER.md": true, "agent.json": true,
}

var agentIdentityFiles = map[string]bool{
	"SOUL.md": true, "IDENTITY.md": true, "AGENTS.md": true,
	"BOOTSTRAP.md": true, "TOOLS.md": true, "HEARTBEAT.md": true,
	"agent.json": true,
}

func (s *Server) handleGetAgentSystemFile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	name := r.PathValue("name")
	if !agentSystemFileAllowlist[name] {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"error": "filename not allowed"})
		return
	}
	if !s.requireAgentReadable(w, r, id) {
		return
	}
	rec, err := s.dataStore.GetAgent(r.Context(), id)
	if err != nil || rec == nil {
		jsonResponse(w, http.StatusNotFound, map[string]any{"error": "not found"})
		return
	}
	caller := s.effectiveUserID(r)

	// Identity files: read the owner's row directly — that's the single
	// source of truth, regardless of who's asking.
	if agentIdentityFiles[name] {
		data, err := s.dataStore.GetAgentFileExact(r.Context(), id, rec.UserID, name)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				jsonResponse(w, http.StatusOK, map[string]any{"content": "", "source": "default"})
				return
			}
			jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"content": string(data), "source": "owner"})
		return
	}

	// Per-user files: prefer caller's own row, fall back to the owner's.
	// `source: "db"` means the caller has authored an override; "owner"
	// means we're showing the agent owner's row by fallback. The
	// frontend uses this to decide whether to show the "Edited" badge
	// and enable the Revert action.
	if data, err := s.dataStore.GetAgentFileExact(r.Context(), id, caller, name); err == nil {
		baseContent := ""
		if rec.UserID != caller {
			if base, err2 := s.dataStore.GetAgentFileExact(r.Context(), id, rec.UserID, name); err2 == nil {
				baseContent = string(base)
			}
		}
		resp := map[string]any{"content": string(data), "source": "db"}
		if baseContent != "" {
			resp["baseContent"] = baseContent
		}
		jsonResponse(w, http.StatusOK, resp)
		return
	} else if !errors.Is(err, store.ErrNotFound) {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if rec.UserID != caller {
		if data, err := s.dataStore.GetAgentFileExact(r.Context(), id, rec.UserID, name); err == nil {
			jsonResponse(w, http.StatusOK, map[string]any{"content": string(data), "source": "owner"})
			return
		} else if !errors.Is(err, store.ErrNotFound) {
			jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
	}
	jsonResponse(w, http.StatusOK, map[string]any{"content": "", "source": "default"})
}

func (s *Server) handlePutAgentSystemFile(w http.ResponseWriter, r *http.Request) {
	if !s.requireWritable(w, r) {
		return
	}
	id := r.PathValue("id")
	name := r.PathValue("name")
	if !agentSystemFileAllowlist[name] {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"error": "filename not allowed"})
		return
	}
	var body struct {
		Content string `json:"content"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	target, ok := s.resolveSystemFileTarget(w, r, id, name)
	if !ok {
		return
	}
	if err := s.dataStore.SaveAgentFile(r.Context(), id, target, name, []byte(body.Content)); err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	s.invalidateUser(target)
	jsonResponse(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleDeleteAgentSystemFile(w http.ResponseWriter, r *http.Request) {
	if !s.requireWritable(w, r) {
		return
	}
	id := r.PathValue("id")
	name := r.PathValue("name")
	if !agentSystemFileAllowlist[name] {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"error": "filename not allowed"})
		return
	}
	target, ok := s.resolveSystemFileTarget(w, r, id, name)
	if !ok {
		return
	}
	if err := s.dataStore.DeleteAgentFile(r.Context(), id, target, name); err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	s.invalidateUser(target)
	jsonResponse(w, http.StatusOK, map[string]any{"ok": true})
}

// resolveSystemFileTarget figures out which user_id row a write/delete
// on (agentID, filename) should hit, and gates access:
//
//   - Identity files (SOUL/IDENTITY/AGENTS/BOOTSTRAP/TOOLS/HEARTBEAT/
//     agent.json) always target the agent owner's row — this is the
//     canonical "shared template". Caller must be the owner or hold
//     platform admin (super_admin session, or type=admin apikey).
//   - Per-user files (USER.md, MEMORY.md) target the caller's own row
//     so each chatter has an independent override. Caller just needs
//     read access to the agent.
//
// Writes 4xx and returns ok=false on permission/lookup failures.
func (s *Server) resolveSystemFileTarget(w http.ResponseWriter, r *http.Request, agentID, name string) (string, bool) {
	rec, err := s.dataStore.GetAgent(r.Context(), agentID)
	if err != nil || rec == nil {
		jsonResponse(w, http.StatusNotFound, map[string]any{"error": "not found"})
		return "", false
	}
	caller := s.effectiveUserID(r)
	ident, _ := auth.FromContext(r.Context())
	if agentIdentityFiles[name] {
		if rec.UserID != caller && !ident.CanAdminPlatform() {
			jsonResponse(w, http.StatusForbidden, map[string]any{"error": "not your agent"})
			return "", false
		}
		return rec.UserID, true
	}
	if !s.requireAgentReadable(w, r, agentID) {
		return "", false
	}
	return caller, true
}

// Workspace files — list / get / upload of agent-produced artifacts.
// Backed by the catalog-backed workspace.Store facade. Agent-root HTTP
// endpoints use the aggregate view (sessionID=""), while in-chat tool
// calls pass a concrete session/project scope so the materialized tree
// follows the project/session view rules.

// workspaceSessionScope validates the URL `?sessionId=` token and returns the
// canonical session_key used by workspace APIs. The lookup is still required:
// it proves the session belongs to the caller's (user_id, agent_id) before the
// token is allowed to scope workspace reads or writes.
func (s *Server) workspaceSessionScope(ctx context.Context, agentID, urlToken string) string {
	tok := strings.TrimSpace(urlToken)
	if tok == "" || s.dataStore == nil {
		return ""
	}
	uid := config.UserIDFromContext(ctx)
	if uid == "" {
		return ""
	}
	if _, _, _, err := s.dataStore.LookupSessionTriple(ctx, uid, agentID, tok); err != nil {
		return ""
	}
	return tok
}

func (s *Server) workspaceSessionScopeForOwnerDraft(ctx context.Context, r *http.Request, agentID, urlToken string) string {
	if sessionID := s.workspaceSessionScope(ctx, agentID, urlToken); sessionID != "" {
		return sessionID
	}
	tok := strings.TrimSpace(urlToken)
	if tok == "" || !s.callerOwnsAgent(r, agentID) {
		return ""
	}
	// Brand-new web chats can upload and browse attachments before their
	// session row exists. The raw URL token is the future session_key, so keep
	// the workspace scope stable before and after SaveSession. Keep this
	// owner-only: public-agent callers must not be able to read arbitrary
	// session scopes by guessing a token.
	return tok
}

// workspaceSessionScopeForUpload resolves the session scope a file upload may
// write to. Owners keep the existing draft-session fallback; non-owner chatters
// may upload only when they can read the agent and provide a session token,
// with a raw-token fallback for a brand-new web chat before SaveSession exists.
func (s *Server) workspaceSessionScopeForUpload(ctx context.Context, r *http.Request, agentID, urlToken string) string {
	if sessionID := s.workspaceSessionScope(ctx, agentID, urlToken); sessionID != "" {
		return sessionID
	}
	tok := strings.TrimSpace(urlToken)
	if tok == "" {
		return ""
	}
	if s.callerOwnsAgent(r, agentID) {
		return tok
	}
	rec, err := s.dataStore.GetAgent(ctx, agentID)
	if err != nil || !s.canReadAgentRecord(r, rec) {
		return ""
	}
	return tok
}

func (s *Server) handleAgentFileList(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if s.workspace == nil {
		jsonResponse(w, http.StatusOK, map[string]any{"files": []any{}})
		return
	}
	if !s.requireAgentReadable(w, r, id) {
		return
	}
	view, err := s.workspaceViewForRequest(r, id)
	if err != nil {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	headRevision, files, err := s.listWorkspaceFiles(r.Context(), s.effectiveUserID(r), view)
	if err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	resp := make([]map[string]any, 0, len(files))
	for _, f := range files {
		if isHiddenScratchFile(f.Path) {
			continue
		}
		item := workspaceFileItemResponse(f)
		if item == nil || item["path"] == "" {
			continue
		}
		resp = append(resp, item)
	}
	jsonResponse(w, http.StatusOK, map[string]any{
		"headRevision": headRevision,
		"files":        resp,
	})
}

func (s *Server) handleAgentFileHead(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if s.workspace == nil {
		jsonResponse(w, http.StatusServiceUnavailable, map[string]any{"error": "no workspace"})
		return
	}
	if !s.requireAgentReadable(w, r, id) {
		return
	}
	view, err := s.workspaceViewForRequest(r, id)
	if err != nil {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	revision, ok := s.currentWorkspaceRevision(r.Context(), view)
	if !ok {
		jsonResponse(w, http.StatusNotImplemented, map[string]any{"error": "workspace revision unavailable for selected backend"})
		return
	}
	jsonResponse(w, http.StatusOK, map[string]any{
		"viewKind": string(view.Kind),
		"revision": revision,
	})
}

func (s *Server) handleAgentFileDelta(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if s.workspace == nil {
		jsonResponse(w, http.StatusServiceUnavailable, map[string]any{"error": "no workspace"})
		return
	}
	if !s.requireAgentReadable(w, r, id) {
		return
	}
	view, err := s.workspaceViewForRequest(r, id)
	if err != nil {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	sinceRaw := strings.TrimSpace(r.URL.Query().Get("since"))
	var since int64
	if sinceRaw != "" {
		since, err = strconv.ParseInt(sinceRaw, 10, 64)
		if err != nil || since < 0 {
			jsonResponse(w, http.StatusBadRequest, map[string]any{"error": "invalid since"})
			return
		}
	}
	files := s.catalogWorkspaceFiles()
	if files == nil {
		jsonResponse(w, http.StatusNotImplemented, map[string]any{"error": "workspace file delta is available only for catalog workspace backend"})
		return
	}
	revision, events, err := files.Delta(r.Context(), workspaceHeadScopeForView(view), since)
	if err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	resp := make([]map[string]any, 0, len(events))
	for _, event := range events {
		if !workspaceViewContainsEvent(view, event) {
			continue
		}
		if event.File != nil && isHiddenScratchFile(workspacePathForView(view, event.File)) {
			continue
		}
		item := map[string]any{
			"fileId":     event.FileID,
			"eventType":  string(event.EventType),
			"revision":   event.Revision,
			"occurredAt": event.OccurredAt.Unix(),
		}
		if event.File != nil {
			item["file"] = workspaceFileResponse(view, event.File)
		}
		resp = append(resp, item)
	}
	jsonResponse(w, http.StatusOK, map[string]any{
		"fromRevision": since,
		"toRevision":   revision,
		"events":       resp,
	})
}

func isHiddenScratchFile(path string) bool {
	base := filepath.Base(path)
	return strings.EqualFold(base, "todo.md")
}

func (s *Server) workspaceViewForRequest(r *http.Request, agentID string) (workspace.ViewRef, error) {
	rawSession := r.URL.Query().Get("sessionId")
	rawProject := r.URL.Query().Get("projectId")
	if rawSession == "" && rawProject == "" && !s.callerOwnsAgent(r, agentID) {
		return workspace.ViewRef{}, fmt.Errorf("session scope required")
	}
	if rawSession != "" {
		sessionID := s.workspaceSessionScopeForOwnerDraft(r.Context(), r, agentID, rawSession)
		if sessionID == "" {
			return workspace.ViewRef{}, fmt.Errorf("invalid session scope")
		}
		if pid := s.resolveSessionProject(r.Context(), r, agentID, rawSession); pid != "" {
			return workspace.ViewRef{Kind: workspace.ViewKindProjectTree, AgentID: agentID, ProjectID: pid, SessionID: sessionID}, nil
		}
		return workspace.ViewRef{Kind: workspace.ViewKindSession, AgentID: agentID, SessionID: sessionID}, nil
	}
	if rawProject != "" {
		return workspace.ViewRef{Kind: workspace.ViewKindProjectTree, AgentID: agentID, ProjectID: rawProject}, nil
	}
	return workspace.ViewRef{Kind: workspace.ViewKindAgentTree, AgentID: agentID}, nil
}

func workspacePathForView(view workspace.ViewRef, file *workspace.FileRecord) string {
	if file == nil {
		return ""
	}
	switch {
	case view.Kind == workspace.ViewKindAgentTree:
		switch file.ScopeKind {
		case workspace.ScopeKindProjectSession:
			return path.Join("projects", file.ProjectID, file.SessionID, file.LogicalPath)
		case workspace.ScopeKindProjectRoot:
			return path.Join("projects", file.ProjectID, file.LogicalPath)
		case workspace.ScopeKindSession:
			return path.Join("sessions", file.SessionID, file.LogicalPath)
		default:
			return file.LogicalPath
		}
	case view.Kind == workspace.ViewKindProjectTree && file.ScopeKind == workspace.ScopeKindProjectSession:
		return path.Join(file.SessionID, file.LogicalPath)
	default:
		return file.LogicalPath
	}
}

func workspaceScopeForUpload(agentID, projectID, sessionID string) workspace.ScopeRef {
	switch {
	case projectID != "" && sessionID != "":
		return workspace.ScopeRef{Kind: workspace.ScopeKindProjectSession, AgentID: agentID, ProjectID: projectID, SessionID: sessionID}
	case projectID != "":
		return workspace.ScopeRef{Kind: workspace.ScopeKindProjectRoot, AgentID: agentID, ProjectID: projectID}
	case sessionID != "":
		return workspace.ScopeRef{Kind: workspace.ScopeKindSession, AgentID: agentID, SessionID: sessionID}
	default:
		return workspace.ScopeRef{Kind: workspace.ScopeKindAgentRoot, AgentID: agentID}
	}
}

func workspaceHeadScopeForView(view workspace.ViewRef) workspace.ScopeRef {
	switch view.Kind {
	case workspace.ViewKindSession:
		return workspace.ScopeRef{Kind: workspace.ScopeKindSession, AgentID: view.AgentID, SessionID: view.SessionID}
	case workspace.ViewKindProjectTree:
		return workspace.ScopeRef{
			Kind:      workspace.ScopeKindProjectTree,
			AgentID:   view.AgentID,
			ProjectID: view.ProjectID,
		}
	default:
		return workspace.ScopeRef{Kind: workspace.ScopeKindAgentTree, AgentID: view.AgentID}
	}
}

func workspaceFileResponse(view workspace.ViewRef, file *workspace.FileRecord) map[string]any {
	if file == nil {
		return nil
	}
	filePath := workspacePathForView(view, file)
	return map[string]any{
		"id":          file.ID,
		"path":        filePath,
		"logicalPath": file.LogicalPath,
		"displayName": file.DisplayName,
		"scopeKind":   string(file.ScopeKind),
		"size":        file.SizeBytes,
		"contentType": file.ContentType,
		"modTime":     file.UpdatedAt.Unix(),
		"updatedAt":   file.UpdatedAt.Unix(),
	}
}

func workspaceViewContainsFile(view workspace.ViewRef, file *workspace.FileRecord) bool {
	if file == nil {
		return false
	}
	switch view.Kind {
	case workspace.ViewKindSession:
		return file.ScopeKind == workspace.ScopeKindSession && file.SessionID == view.SessionID
	case workspace.ViewKindProjectTree:
		if file.ProjectID != view.ProjectID {
			return false
		}
		if file.ScopeKind == workspace.ScopeKindProjectRoot {
			return true
		}
		if file.ScopeKind != workspace.ScopeKindProjectSession {
			return false
		}
		return view.SessionID == "" || file.SessionID == view.SessionID
	default:
		return true
	}
}

func workspaceViewContainsEvent(view workspace.ViewRef, event workspace.FileDeltaEvent) bool {
	if event.File != nil {
		return workspaceViewContainsFile(view, event.File)
	}
	switch view.Kind {
	case workspace.ViewKindSession:
		return event.Kind == workspace.ScopeKindSession && event.SessionID == view.SessionID
	case workspace.ViewKindProjectTree:
		if event.ProjectID != view.ProjectID {
			return false
		}
		switch event.Kind {
		case workspace.ScopeKindProjectRoot:
			return true
		case workspace.ScopeKindProjectSession:
			return view.SessionID == "" || event.SessionID == view.SessionID
		default:
			return false
		}
	default:
		return true
	}
}

func (s *Server) handleAgentFile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	fileID := normalizedFilePathValue(r)
	if fileID == "" {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"error": "file id required"})
		return
	}
	if !s.requireAgentReadable(w, r, id) {
		return
	}
	fileIDs := workspaceFilePathCandidates(fileID)
	for _, candidate := range fileIDs {
		if data, displayName, ok := s.tryReadSkillFileForRequest(r, id, candidate); ok {
			setFileResponseHeaders(w, r, displayName)
			_, _ = w.Write(data)
			return
		}
	}
	if s.workspace != nil {
		view, vErr := s.workspaceViewForRequest(r, id)
		if vErr != nil {
			jsonResponse(w, http.StatusBadRequest, map[string]any{"error": vErr.Error()})
			return
		}
		firstErr := workspace.ErrNotFound
		for _, candidate := range fileIDs {
			rc, displayName, err := s.openWorkspaceFile(r.Context(), s.effectiveUserID(r), view, candidate)
			if err == nil {
				defer rc.Close()
				setFileResponseHeaders(w, r, displayName)
				_, _ = io.Copy(w, rc)
				return
			}
			if !errors.Is(err, workspace.ErrNotFound) {
				firstErr = err
			}
		}
		if view.Kind == workspace.ViewKindAgentTree {
			for _, candidate := range fileIDs {
				rc, displayName, err := s.openUniqueAgentTreeLogicalFile(r.Context(), s.effectiveUserID(r), view, candidate)
				if err == nil {
					defer rc.Close()
					setFileResponseHeaders(w, r, displayName)
					_, _ = io.Copy(w, rc)
					return
				}
				if !errors.Is(err, workspace.ErrNotFound) {
					firstErr = err
				}
			}
		}
		for _, candidate := range fileIDs {
			file, rc, err := s.openCatalogWorkspaceFileByID(r.Context(), candidate)
			if err == nil {
				defer rc.Close()
				setFileResponseHeaders(w, r, file.DisplayName)
				_, _ = io.Copy(w, rc)
				return
			}
			if !errors.Is(err, workspace.ErrNotFound) {
				firstErr = err
			}
		}
		jsonResponse(w, http.StatusNotFound, map[string]any{"error": firstErr.Error()})
		return
	}
	jsonResponse(w, http.StatusServiceUnavailable, map[string]any{"error": "no workspace"})
}

func normalizedFilePathValue(r *http.Request) string {
	return strings.TrimPrefix(r.PathValue("path"), "/")
}

func workspaceFilePathCandidates(fileID string) []string {
	candidates := []string{fileID}
	if decoded, err := url.PathUnescape(fileID); err == nil && decoded != fileID {
		candidates = append(candidates, decoded)
	}
	return candidates
}

func (s *Server) openCatalogWorkspaceFileByID(ctx context.Context, fileID string) (*workspace.FileRecord, io.ReadCloser, error) {
	files := s.catalogWorkspaceFiles()
	if files == nil {
		return nil, nil, workspace.ErrNotFound
	}
	return files.OpenFile(ctx, fileID)
}

// tryReadSkillFileForRequest serves chat-surfaced `skills/<name>/<rel>` files
// from the caller's user-scope or the agent-scope skill store. Skill files are
// not workspace catalog entries, so this is a narrow fallback before normal
// workspace file resolution.
func (s *Server) tryReadSkillFileForRequest(r *http.Request, agentID, logicalPath string) ([]byte, string, bool) {
	skillName, rel, ok := skillPathParts(logicalPath)
	if !ok {
		return nil, "", false
	}
	for _, candidate := range s.skillFileCandidates(r, agentID, skillName) {
		ws := s.workspaceStore
		owner := candidate.owner
		if s.usesSharedHomeSkills() {
			ws = nil
			owner = ""
		}
		if ws != nil {
			if err := skills.HydrateSkillsDown(r.Context(), ws, owner, candidate.rootDir); err != nil {
				slog.Debug("skill bundle hydrate before file read failed",
					"agent", agentID, "owner", owner, "skill", skillName, "error", err)
			}
		}
		data, _, err := skills.ReadSkillDraftOrPublishedFile(
			r.Context(),
			ws,
			owner,
			skillName,
			candidate.rootDir,
			rel,
		)
		if err == nil {
			return data, rel, true
		}
		if !errors.Is(err, os.ErrNotExist) && !errors.Is(err, workspace.ErrNotFound) {
			slog.Debug("skill file read failed",
				"agent", agentID, "owner", candidate.owner, "skill", skillName, "path", rel, "error", err)
		}
	}
	return nil, "", false
}

// skillFileCandidate is one local skill root plus its matching workspace store
// owner key. rootDir is the `.../skills` directory passed to the skills package.
type skillFileCandidate struct {
	owner   string
	rootDir string
}

// skillFileCandidates returns readable skill stores in runtime precedence for
// an agent file request: caller user-scope first, then this agent's own scope.
// Global bundled skills are intentionally omitted because the chat attachment
// links are produced for files the user or agent created/installed at runtime.
func (s *Server) skillFileCandidates(r *http.Request, agentID, skillName string) []skillFileCandidate {
	out := make([]skillFileCandidate, 0, 2)
	if uid := s.effectiveUserID(r); uid != "" {
		userRoot, err := config.UserSkillsDir(uid)
		if err != nil {
			return out
		}
		if hasLocalSkillFile(userRoot, skillName) || (!s.usesSharedHomeSkills() && hasRemoteSkill(s.workspaceStore, skills.UserSkillOwner(uid), skillName, r.Context())) {
			out = append(out, skillFileCandidate{
				owner:   skills.UserSkillOwner(uid),
				rootDir: userRoot,
			})
		}
	}
	if agentHome, err := config.AgentHomeDir(agentID); err == nil {
		agentRoot := filepath.Join(agentHome, "skills")
		if hasLocalSkillFile(agentRoot, skillName) || (!s.usesSharedHomeSkills() && hasRemoteSkill(s.workspaceStore, agentID, skillName, r.Context())) {
			out = append(out, skillFileCandidate{owner: agentID, rootDir: agentRoot})
		}
	}
	return out
}

// hasLocalSkillFile reports whether a skill has either a published local tree
// or an active local draft. It avoids hydrating every request when the skill is
// clearly absent from this node.
func hasLocalSkillFile(rootDir, skillName string) bool {
	if rootDir == "" || skillName == "" {
		return false
	}
	if _, err := os.Stat(filepath.Join(rootDir, skillName, "SKILL.md")); err == nil {
		return true
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(rootDir), ".skill-drafts", skillName, "files")); err == nil {
		return true
	}
	return false
}

// hasRemoteSkill checks for the small marker objects that prove a skill exists
// in the shared workspace store. The caller decides whether to hydrate/read it.
func hasRemoteSkill(ws workspace.Store, owner, skillName string, ctx context.Context) bool {
	if ws == nil || owner == "" || skillName == "" {
		return false
	}
	if _, err := ws.Stat(ctx, owner, "", "", path.Join("skill-drafts", skillName, "draft.json")); err == nil {
		return true
	}
	if _, err := ws.Stat(ctx, owner, "", "", path.Join("skill-bundles", skillName, "manifest.json")); err == nil {
		return true
	}
	return false
}

// skillPathParts parses the skill-creator convention `skills/<skill>/<file>`.
// It rejects absolute paths, bare directories, and suspicious skill names so the
// file endpoint cannot be used as a generic filesystem reader.
func skillPathParts(p string) (skillName, relPath string, ok bool) {
	if filepath.IsAbs(p) {
		return "", "", false
	}
	clean := filepath.ToSlash(filepath.Clean(p))
	if clean == "skills" || !strings.HasPrefix(clean, "skills/") {
		return "", "", false
	}
	rest := strings.TrimPrefix(clean, "skills/")
	parts := strings.SplitN(rest, "/", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", false
	}
	if strings.Contains(parts[0], "..") {
		return "", "", false
	}
	return parts[0], parts[1], true
}

func (s *Server) handleAgentFilePatch(w http.ResponseWriter, r *http.Request) {
	if !s.requireWritable(w, r) {
		return
	}
	id := r.PathValue("id")
	fileID := normalizedFilePathValue(r)
	if s.workspace == nil {
		jsonResponse(w, http.StatusServiceUnavailable, map[string]any{"error": "no workspace"})
		return
	}
	if fileID == "" {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"error": "file id required"})
		return
	}
	if s.requireAgentOwner(w, r, id) == nil {
		return
	}
	var req struct {
		LogicalPath string `json:"logicalPath"`
		ProjectID   string `json:"projectId"`
		SessionID   string `json:"sessionId"`
		ScopeKind   string `json:"scopeKind"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"error": "invalid request"})
		return
	}
	req.LogicalPath = strings.TrimSpace(req.LogicalPath)
	req.ProjectID = strings.TrimSpace(req.ProjectID)
	req.SessionID = strings.TrimSpace(req.SessionID)
	if req.LogicalPath == "" {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"error": "logicalPath required"})
		return
	}
	scope := workspaceScopeForUpload(id, req.ProjectID, req.SessionID)
	if req.ScopeKind != "" && req.ScopeKind != string(scope.Kind) {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"error": "scopeKind does not match project/session context"})
		return
	}
	view := workspace.ViewRef{Kind: workspace.ViewKindAgentTree, AgentID: id}
	switch scope.Kind {
	case workspace.ScopeKindProjectSession:
		view = workspace.ViewRef{Kind: workspace.ViewKindProjectTree, AgentID: id, ProjectID: scope.ProjectID, SessionID: scope.SessionID}
	case workspace.ScopeKindProjectRoot:
		view = workspace.ViewRef{Kind: workspace.ViewKindProjectTree, AgentID: id, ProjectID: scope.ProjectID}
	case workspace.ScopeKindSession:
		view = workspace.ViewRef{Kind: workspace.ViewKindSession, AgentID: id, SessionID: scope.SessionID}
	}
	fileItem, err := s.renameWorkspaceFile(r.Context(), view, fileID, req.LogicalPath)
	if err == nil {
		jsonResponse(w, http.StatusOK, map[string]any{"ok": true, "file": workspaceFileItemResponse(fileItem)})
		return
	}
	if !errors.Is(err, workspace.ErrNotFound) {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	files := s.catalogWorkspaceFiles()
	if files == nil {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	file, err := files.UpdateFile(r.Context(), fileID, scope, req.LogicalPath)
	if err != nil {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	jsonResponse(w, http.StatusOK, map[string]any{"ok": true, "file": workspaceFileResponse(view, file)})
}

func (s *Server) handleAgentFileDelete(w http.ResponseWriter, r *http.Request) {
	if !s.requireWritable(w, r) {
		return
	}
	id := r.PathValue("id")
	fileID := normalizedFilePathValue(r)
	if s.workspace == nil {
		jsonResponse(w, http.StatusServiceUnavailable, map[string]any{"error": "no workspace"})
		return
	}
	if fileID == "" {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"error": "file id required"})
		return
	}
	if s.requireAgentOwner(w, r, id) == nil {
		return
	}
	view, err := s.workspaceViewForRequest(r, id)
	if err != nil {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if err := s.restoreArchivedWorkspaceView(r.Context(), s.effectiveUserID(r), view); err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	err = s.workspace.Store.Delete(r.Context(), view.AgentID, view.ProjectID, view.SessionID, fileID)
	if err != nil {
		if !errors.Is(err, workspace.ErrNotFound) {
			jsonResponse(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		if err := s.deleteCatalogWorkspaceFileByID(r.Context(), fileID); err != nil {
			jsonResponse(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
	}
	jsonResponse(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) renameWorkspaceFile(ctx context.Context, view workspace.ViewRef, oldPath, newPath string) (workspaceFileItem, error) {
	if s.workspace == nil || s.workspace.Store == nil {
		return workspaceFileItem{}, errors.New("no workspace")
	}
	if oldPath == "" || newPath == "" {
		return workspaceFileItem{}, workspace.ErrNotFound
	}
	rc, err := s.workspace.Store.Get(ctx, view.AgentID, view.ProjectID, view.SessionID, oldPath)
	if err != nil {
		return workspaceFileItem{}, err
	}
	defer rc.Close()
	if _, err := s.workspace.Store.Stat(ctx, view.AgentID, view.ProjectID, view.SessionID, newPath); err == nil {
		return workspaceFileItem{}, fmt.Errorf("workspace: destination already exists")
	} else if !errors.Is(err, workspace.ErrNotFound) {
		return workspaceFileItem{}, err
	}
	info, _ := s.workspace.Store.Stat(ctx, view.AgentID, view.ProjectID, view.SessionID, oldPath)
	contentType := ""
	if info != nil {
		contentType = info.ContentType
	}
	data, err := io.ReadAll(rc)
	if err != nil {
		return workspaceFileItem{}, err
	}
	if err := s.workspace.Store.Put(ctx, view.AgentID, view.ProjectID, view.SessionID, newPath, bytes.NewReader(data), int64(len(data)), contentType); err != nil {
		return workspaceFileItem{}, err
	}
	if err := s.workspace.Store.Delete(ctx, view.AgentID, view.ProjectID, view.SessionID, oldPath); err != nil {
		_ = s.workspace.Store.Delete(ctx, view.AgentID, view.ProjectID, view.SessionID, newPath)
		return workspaceFileItem{}, err
	}
	nextInfo, err := s.workspace.Store.Stat(ctx, view.AgentID, view.ProjectID, view.SessionID, newPath)
	if err != nil {
		return workspaceFileItem{}, err
	}
	item := workspaceFileItemFromObject(view, *nextInfo)
	s.fillCatalogWorkspaceFileID(ctx, view, &item)
	return item, nil
}

func (s *Server) deleteCatalogWorkspaceFileByID(ctx context.Context, fileID string) error {
	files := s.catalogWorkspaceFiles()
	if files == nil {
		return workspace.ErrNotFound
	}
	return files.DeleteFile(ctx, fileID)
}

func (s *Server) handleAgentFileUpload(w http.ResponseWriter, r *http.Request) {
	if !s.requireWritable(w, r) {
		return
	}
	id := r.PathValue("id")
	if s.workspace == nil {
		jsonResponse(w, http.StatusServiceUnavailable, map[string]any{"error": "no workspace"})
		return
	}
	if !s.requireAgentReadable(w, r, id) {
		return
	}
	if err := r.ParseMultipartForm(64 << 20); err != nil {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	headers := r.MultipartForm.File["file"]
	if len(headers) == 0 {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"error": "no file"})
		return
	}
	sessionKey := r.URL.Query().Get("sessionId")
	sessionID := s.workspaceSessionScopeForUpload(r.Context(), r, id, sessionKey)
	if !s.callerOwnsAgent(r, id) && sessionID == "" {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"error": "sessionId required"})
		return
	}
	projectID := ""
	if s.callerOwnsAgent(r, id) || s.workspaceSessionScope(r.Context(), id, sessionKey) != "" {
		projectID = s.resolveSessionProject(r.Context(), r, id, sessionKey)
	}
	scope := workspaceScopeForUpload(id, projectID, sessionID)
	view := workspace.ViewRef{Kind: workspace.ViewKindAgentTree, AgentID: id}
	switch {
	case projectID != "" && sessionID != "":
		view = workspace.ViewRef{Kind: workspace.ViewKindProjectTree, AgentID: id, ProjectID: projectID, SessionID: sessionID}
	case sessionID != "":
		view = workspace.ViewRef{Kind: workspace.ViewKindSession, AgentID: id, SessionID: sessionID}
	case projectID != "":
		view = workspace.ViewRef{Kind: workspace.ViewKindProjectTree, AgentID: id, ProjectID: projectID}
	}
	if err := s.restoreArchivedWorkspaceView(r.Context(), s.effectiveUserID(r), view); err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	saved := make([]map[string]any, 0, len(headers))
	for _, h := range headers {
		fh, err := h.Open()
		if err != nil {
			jsonResponse(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		data, err := io.ReadAll(fh)
		fh.Close()
		if err != nil {
			jsonResponse(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		if err := s.workspace.Store.Put(r.Context(), scope.AgentID, scope.ProjectID, scope.SessionID, h.Filename, bytes.NewReader(data), int64(len(data)), h.Header.Get("Content-Type")); err != nil {
			jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		info, err := s.workspace.Store.Stat(r.Context(), scope.AgentID, scope.ProjectID, scope.SessionID, h.Filename)
		if err != nil {
			jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		fileItem := workspaceFileItemFromObject(view, *info)
		s.fillCatalogWorkspaceFileID(r.Context(), view, &fileItem)
		item := workspaceFileItemResponse(fileItem)
		if item != nil {
			saved = append(saved, item)
		}
	}
	jsonResponse(w, http.StatusOK, map[string]any{"ok": true, "files": saved})
}

// handleAgentFilesZip streams a zip of every workspace file for the agent
// (or just one session when ?sessionId= is set). When ?path= is set, only
// files at that displayed relative path, or below that directory, are
// included. Files keep the same archive layout as the existing whole-workspace
// download.
func (s *Server) handleAgentFilesZip(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if s.workspace == nil {
		http.Error(w, "no workspace", http.StatusServiceUnavailable)
		return
	}
	if !s.requireAgentReadable(w, r, id) {
		return
	}
	view, err := s.workspaceViewForRequest(r, id)
	if err != nil {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	_, files, err := s.listWorkspaceFiles(r.Context(), s.effectiveUserID(r), view)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	filterPath := workspaceZipPathFilter(r.URL.Query().Get("path"))
	archiveName := fmt.Sprintf("%s.zip", id)
	switch view.Kind {
	case workspace.ViewKindSession:
		if view.SessionID != "" {
			archiveName = fmt.Sprintf("%s-%s.zip", id, view.SessionID)
		}
	case workspace.ViewKindProjectTree:
		if view.ProjectID != "" && view.SessionID != "" {
			archiveName = fmt.Sprintf("%s-%s-%s.zip", id, view.ProjectID, view.SessionID)
		} else if view.ProjectID != "" {
			archiveName = fmt.Sprintf("%s-%s.zip", id, view.ProjectID)
		}
	}
	if filterPath != "" {
		archiveName = strings.TrimSuffix(archiveName, ".zip") + "-" + workspaceZipArchiveSegment(filterPath) + ".zip"
	}
	wrapper := strings.TrimSuffix(archiveName, ".zip") + "/"

	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, archiveName))

	zw := zip.NewWriter(w)
	written, skipped, failed := 0, 0, 0
	for _, file := range files {
		if isHiddenScratchFile(file.Path) {
			skipped++
			continue
		}
		entryName := file.Path
		if entryName == "" {
			skipped++
			continue
		}
		displayPath := strings.Trim(strings.TrimSpace(logicalPathForWorkspaceObject(view, entryName)), "/")
		if filterPath != "" && !workspaceZipPathMatches(filterPath, displayPath, entryName) {
			skipped++
			continue
		}
		hdr := &zip.FileHeader{
			Name:     wrapper + entryName,
			Method:   zip.Deflate,
			Modified: time.Unix(file.ModTime, 0),
		}
		entry, err := zw.CreateHeader(hdr)
		if err != nil {
			slog.Warn("zip: create entry failed", "agent", id, "path", entryName, "err", err)
			failed++
			continue
		}
		rc, _, err := s.openWorkspaceFile(r.Context(), s.effectiveUserID(r), view, file.Path)
		if err != nil {
			slog.Warn("zip: open object failed", "agent", id, "path", entryName, "err", err)
			failed++
			continue
		}
		_, copyErr := io.Copy(entry, rc)
		rc.Close()
		if copyErr != nil {
			slog.Warn("zip: copy failed", "agent", id, "path", entryName, "file_id", file.ID, "err", copyErr)
			failed++
			continue
		}
		written++
	}
	if err := zw.Close(); err != nil {
		slog.Warn("zip: writer close failed", "agent", id, "err", err)
	}
	slog.Info("zip: archive sent", "agent", id, "archive", archiveName,
		"files", len(files), "written", written, "skipped", skipped, "failed", failed)
}

func workspaceZipPathFilter(raw string) string {
	raw = strings.TrimSpace(strings.ReplaceAll(raw, "\\", "/"))
	if raw == "" {
		return ""
	}
	parts := strings.Split(raw, "/")
	cleaned := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" || part == "." {
			continue
		}
		if part == ".." {
			return ""
		}
		cleaned = append(cleaned, part)
	}
	return strings.Join(cleaned, "/")
}

func workspaceZipPathMatches(filterPath, displayPath, entryName string) bool {
	return workspaceZipPathSingleMatch(filterPath, displayPath) || workspaceZipPathSingleMatch(filterPath, entryName)
}

func workspaceZipPathSingleMatch(filterPath, candidate string) bool {
	candidate = strings.Trim(strings.TrimSpace(candidate), "/")
	return candidate == filterPath || strings.HasPrefix(candidate, filterPath+"/")
}

func workspaceZipArchiveSegment(p string) string {
	base := path.Base(strings.Trim(strings.TrimSpace(p), "/"))
	if base == "." || base == "/" || base == "" {
		return "workspace"
	}
	var b strings.Builder
	for _, r := range base {
		switch {
		case r >= 'a' && r <= 'z':
			b.WriteRune(r)
		case r >= 'A' && r <= 'Z':
			b.WriteRune(r)
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-.")
	if out == "" {
		return "workspace"
	}
	return out
}

// handleAgentWorkspaceReveal opens the chatter's workspace folder in
// the operator's native file browser (Finder/Explorer/xdg-open).
// Self-hosted only — hosted deployments don't have a meaningful
// concept of "the operator's local filesystem" and the chatter
// doesn't own the daemon, so exposing this would be a privilege
// leak. Reads sessionId / projectId from the query string, mirrors
// fileScopeForRequest's resolution (session_key validation, project
// lookup) so the revealed dir matches what the chat-side Workspace
// panel is showing.
//
// Best-effort: returns 200 with the resolved path on success, 4xx
// on bad scope, 503 when the configured workspace store doesn't
// expose a host path (S3 / R2 deploys), 500 if the OS open command
// fails. Non-blocking — we don't wait for Finder to actually
// surface the window.
func (s *Server) handleAgentWorkspaceReveal(w http.ResponseWriter, r *http.Request) {
	if buildinfo.IsHostedDeploy() {
		jsonResponse(w, http.StatusForbidden, map[string]any{"error": "workspace reveal is disabled on hosted deployments"})
		return
	}
	id := r.PathValue("id")
	if s.workspaceStore == nil {
		jsonResponse(w, http.StatusServiceUnavailable, map[string]any{"error": "no workspace store configured"})
		return
	}
	if !s.requireAgentReadable(w, r, id) {
		return
	}

	scoper, ok := s.workspaceStore.(workspace.LocalScoper)
	if !ok {
		jsonResponse(w, http.StatusServiceUnavailable, map[string]any{"error": "workspace store has no local path (e.g. S3-backed) — open in Finder is unavailable"})
		return
	}

	rawSession := r.URL.Query().Get("sessionId")
	rawProject := r.URL.Query().Get("projectId")

	// Resolve to the same (project, session_key) the chat-side panel is
	// scoped to. Empty rawSession + non-empty projectId means project
	// landing — reveal the project root. Empty both means agent root
	// (admin browser); we still allow it because requireAgentReadable
	// has already gated access.
	sessionID := ""
	projectID := rawProject
	if rawSession != "" {
		sessionID = s.workspaceSessionScopeForOwnerDraft(r.Context(), r, id, rawSession)
		if sessionID == "" {
			jsonResponse(w, http.StatusBadRequest, map[string]any{"error": "invalid session scope"})
			return
		}
		if pid := s.resolveSessionProject(r.Context(), r, id, rawSession); pid != "" {
			projectID = pid
		}
	}

	dir, ok := scoper.LocalScopeDir(id, projectID, sessionID)
	if !ok || dir == "" {
		jsonResponse(w, http.StatusServiceUnavailable, map[string]any{"error": "workspace store did not return a host path"})
		return
	}

	// Pre-create the dir so `open <missing-path>` doesn't error out
	// on a brand-new chat that hasn't written any files yet — empty
	// folder still feels like progress to the user.
	if err := os.MkdirAll(dir, 0o755); err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}

	if err := openInFileBrowser(dir); err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	jsonResponse(w, http.StatusOK, map[string]any{"ok": true, "path": dir})
}

// openInFileBrowser shells out to the platform-appropriate "open"
// command. macOS and Linux behave consistently (open the directory
// in the default file manager); Windows uses explorer.exe. We
// deliberately don't wait on the child — Finder in particular
// returns immediately, and there's no useful exit code to surface
// either way.
func openInFileBrowser(path string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", path)
	case "windows":
		// `explorer` returns exit code 1 even on success, so we
		// don't check err. The only real failure mode is "binary
		// not on PATH", which Start() reports.
		cmd = exec.Command("explorer", path)
		return cmd.Start()
	default:
		// Linux / *BSD — xdg-open is the freedesktop standard.
		cmd = exec.Command("xdg-open", path)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("open %s: %w", path, err)
	}
	// Detach: we don't care about the file manager's lifetime.
	go func() { _ = cmd.Wait() }()
	return nil
}

// setFileResponseHeaders picks the right Content-Type for a user-produced
// workspace file and locks down agent-generated HTML so it can't reach the
// app's cookies/storage or wait on public CDNs even if the user opens the
// URL in a bare tab. The
// Content-Type derived from the extension is what lets iframes render the
// file (octet-stream → about:blank, since iframes don't sniff). The CSP
// sandbox protection mirrors the chat preview's iframe sandbox, while the
// source allow-list keeps offline/intranet deployments from hanging on
// unreachable remote fonts, scripts, images, or fetches.
func setFileResponseHeaders(w http.ResponseWriter, r *http.Request, path string) {
	ext := strings.ToLower(filepath.Ext(path))
	ctype := mime.TypeByExtension(ext)
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if ext == ".html" || ext == ".htm" {
		w.Header().Set("Content-Security-Policy", strings.Join([]string{
			"sandbox allow-scripts",
			"default-src 'none'",
			"img-src 'self' data: blob:",
			"media-src 'self' data: blob:",
			"style-src 'self' 'unsafe-inline'",
			"script-src 'self' 'unsafe-inline'",
			"font-src 'self' data:",
			"connect-src 'none'",
			"frame-src 'none'",
			"child-src 'none'",
			"worker-src 'none'",
			"object-src 'none'",
			"manifest-src 'none'",
			"prefetch-src 'none'",
			"form-action 'none'",
		}, "; "))
	} else if ext == ".svg" {
		w.Header().Set("Content-Security-Policy", strings.Join([]string{
			"default-src 'none'",
			"img-src 'self' data: blob:",
			"style-src 'self' 'unsafe-inline'",
			"script-src 'none'",
			"font-src 'self' data:",
			"connect-src 'none'",
			"frame-src 'none'",
			"child-src 'none'",
			"worker-src 'none'",
			"object-src 'none'",
			"manifest-src 'none'",
			"prefetch-src 'none'",
			"form-action 'none'",
		}, "; "))
	}
	if r != nil && r.URL.Query().Get("download") == "1" {
		w.Header().Set("Content-Disposition", attachmentDisposition(path))
	}
}

func attachmentDisposition(path string) string {
	base := filepath.Base(path)
	var ascii strings.Builder
	for _, r := range base {
		if r < 0x20 || r > 0x7e || r == '"' || r == '\\' {
			ascii.WriteByte('_')
			continue
		}
		ascii.WriteRune(r)
	}
	return fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`,
		ascii.String(), url.PathEscape(base))
}

func defaultIfEmpty(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}

// invalidateUser drops the user's lazy-loaded UserSpace so the next
// access reloads it from the DB. The gateway implements InvalidateUser
// behind the api.UserResolver interface.
func (s *Server) invalidateUser(userID string) {
	if userID == "" || s.userResolver == nil {
		return
	}
	if r, ok := s.userResolver.(interface{ InvalidateUser(string) }); ok {
		r.InvalidateUser(userID)
	}
	slog.Debug("invalidated user space", "user", userID)
}

// invalidateAgent drops every cached UserSpace that holds this agent —
// owner plus any foreign caller that lazy-attached via EnsureAgent
// (super_admin chat, public-link viewer, apikey user). Use this after
// writes that mutate the agent's resolved runtime (agents.defaults,
// agent-scope providers); plain user-scope writes can stick with
// invalidateUser.
func (s *Server) invalidateAgent(agentID string) {
	if agentID == "" || s.userResolver == nil {
		return
	}
	if r, ok := s.userResolver.(interface{ InvalidateAgent(string) }); ok {
		r.InvalidateAgent(agentID)
	}
	slog.Debug("invalidated user spaces holding agent", "agent", agentID)
}

// requireOwnerOrSuperAdmin guards endpoints that mutate another user's
// resources.
func (s *Server) requireOwnerOrSuperAdmin(w http.ResponseWriter, r *http.Request, ownerID string) bool {
	ident, ok := auth.FromContext(r.Context())
	if !ok {
		jsonResponse(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
		return false
	}
	if ident.UserID == ownerID || ident.Role == users.RoleSuperAdmin {
		return true
	}
	jsonResponse(w, http.StatusForbidden, map[string]any{"error": "forbidden"})
	return false
}

var _ workspace.Store = (workspace.Store)(nil)

// handleListAgentRegisteredTools returns the live tool registry for the
// specified agent. Drives the Tools tab's allowlist checkbox picker —
// the operator clicks rather than typing tool names from memory.
//
// Permission is read-level (owner / super_admin / shared-link viewer)
// rather than owner-only because viewers might want to see what they
// have access to, even if they can't change the allowlist. The PUT
// path stays owner-gated.
func (s *Server) handleListAgentRegisteredTools(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !s.requireAgentReadable(w, r, id) {
		return
	}
	ag := s.resolveAgent(r, id)
	if ag == nil {
		// Agent isn't loaded in the caller's UserSpace and lazy-attach
		// also failed. We could fall back to the DB record, but the
		// whole point of this endpoint is the LIVE registry (MCP tools
		// only exist once the agent is attached), so a 404 here is
		// honest rather than misleadingly returning just the builtins.
		jsonResponse(w, http.StatusNotFound, map[string]any{"error": "agent not loaded"})
		return
	}
	toolList := ag.RegisteredTools()
	if toolList == nil {
		toolList = []tools.ToolInfo{}
	}
	jsonResponse(w, http.StatusOK, map[string]any{"tools": toolList})
}
