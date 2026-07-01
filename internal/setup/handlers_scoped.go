package setup

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/fastclaw-ai/fastclaw/internal/auth"
	"github.com/fastclaw-ai/fastclaw/internal/config"
	"github.com/fastclaw-ai/fastclaw/internal/scope"
	"github.com/fastclaw-ai/fastclaw/internal/store"
	"github.com/fastclaw-ai/fastclaw/internal/users"
)

// Scope-aware CRUD for providers + channels (and a generic settings
// endpoint). Authorization:
//
//   scope=system → READ: any authenticated user (system providers are
//                  designed to be inheritable; api keys are masked on
//                  the way out). WRITE: super_admin only.
//   scope=user   → super_admin OR scopeId == caller's user_id
//   scope=agent  → super_admin OR caller owns the agent
//
// All four routes share the same gating helper so the rules stay aligned.

// scopeOp distinguishes read vs mutating access for authorizeScope. The
// only place this matters today is system scope: regular users may list
// inherited system providers but never edit them.
type scopeOp int

const (
	scopeRead scopeOp = iota
	scopeWrite
)

// authorizeScope returns true if the request is allowed at (scope, scopeID)
// for the given op. Mutating callers should additionally pass through
// `requireWritable` (which rejects super_admin actAs mode).
func (s *Server) authorizeScope(w http.ResponseWriter, r *http.Request, sc, scopeID string, op scopeOp) bool {
	ident, ok := auth.FromContext(r.Context())
	if !ok {
		jsonResponse(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "unauthorized"})
		return false
	}
	if ident.Role == users.RoleSuperAdmin {
		return true
	}
	switch sc {
	case scope.System:
		// System scope is broadcast: every agent inherits from it. Reads
		// are open so the dashboard can show a non-admin which providers
		// they're inheriting and the runtime can resolve them. Writes
		// stay locked to super_admin (the upstream business reason for
		// the gate hasn't changed).
		if op == scopeRead {
			return true
		}
		jsonResponse(w, http.StatusForbidden, map[string]any{"ok": false, "error": "super_admin required to mutate system scope"})
		return false
	case scope.User:
		if scopeID != ident.UserID {
			jsonResponse(w, http.StatusForbidden, map[string]any{"ok": false, "error": "cannot manage other users' configs"})
			return false
		}
		// app_user accounts are end-users provisioned by a downstream
		// app — they shouldn't be able to redirect their LLM provider
		// or fork channel bindings out from under the calling app.
		// Reads are still allowed (so the agent runtime can see what
		// the upstream stack configured for them); only mutating
		// callers reach this path via requireWritable, but we hard-
		// reject up front to be unambiguous.
		if ident.Role == users.RoleAppUser {
			jsonResponse(w, http.StatusForbidden, map[string]any{"ok": false, "error": "app_user cannot manage user-scope configs"})
			return false
		}
		return true
	case scope.Agent:
		// Must own the agent. We do an inexpensive store lookup to verify.
		if s.dataStore == nil {
			jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "store not configured"})
			return false
		}
		rec, err := s.dataStore.GetAgent(r.Context(), scopeID)
		if err != nil || rec == nil {
			jsonResponse(w, http.StatusForbidden, map[string]any{"ok": false, "error": "agent not yours"})
			return false
		}
		if rec.UserID == ident.UserID {
			return true
		}
		// Non-owner read access on a shared agent: when the owner has
		// shareModelConfig on (default), the agent's runtime resolution
		// already includes its agent-scope providers for chatters
		// (EnsureAgent overlays them in). The Models tab in the chatter's
		// agent-settings dialog needs to surface those same rows — with
		// masked keys — so the chatter knows which credentials the agent
		// is using and which models are available. Writes stay owner-only.
		if op == scopeRead {
			if agentShareModelConfig(rec) {
				if s.canReadAgentRecord(r, rec) || s.callerOwnsAgent(r, scopeID) {
					return true
				}
			}
		}
		jsonResponse(w, http.StatusForbidden, map[string]any{"ok": false, "error": "agent not yours"})
		return false
	default:
		jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid scope"})
		return false
	}
}

// listConfigsByScope is the HTTP-side bridge to store.ListConfigs:
// translates the (scope, scopeID) URL idiom into (userID, agentID).
// New code should call store.ListConfigs directly with explicit
// ownership; this helper exists so the dashboard's scope-keyed routes
// don't have to inline the conversion at every call site.
func (s *Server) listConfigsByScope(ctx context.Context, kind, sc, scopeID string) ([]store.ConfigRecord, error) {
	uid, aid := scope.OwnershipFromScope(sc, scopeID)
	return s.dataStore.ListConfigs(ctx, kind, uid, aid)
}

// getConfigByNameScope is the GetConfigByName variant of the same bridge.
func (s *Server) getConfigByNameScope(ctx context.Context, kind, sc, scopeID, name string) (*store.ConfigRecord, error) {
	uid, aid := scope.OwnershipFromScope(sc, scopeID)
	return s.dataStore.GetConfigByName(ctx, kind, uid, aid, name)
}

// scopeFromQuery reads the scope/scopeId query parameters with sensible
// defaults: missing scope falls through to the caller's user scope so a
// regular user's `GET /api/providers` returns "their" providers.
func scopeFromQuery(r *http.Request) (string, string) {
	sc := r.URL.Query().Get("scope")
	scopeID := r.URL.Query().Get("scopeId")
	if sc == "" {
		ident, _ := auth.FromContext(r.Context())
		if ident.Role == users.RoleSuperAdmin {
			sc = scope.System
		} else {
			sc = scope.User
			scopeID = ident.UserID
		}
	}
	return sc, scopeID
}

// --- Providers ---

func (s *Server) handleListProviders(w http.ResponseWriter, r *http.Request) {
	sc, scopeID := scopeFromQuery(r)
	if !s.authorizeScope(w, r, sc, scopeID, scopeRead) {
		return
	}
	rows, err := s.listConfigsByScope(r.Context(), store.KindProvider, sc, scopeID)
	if err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		pc := config.ProviderConfig{}
		if blob, err := json.Marshal(r.Data); err == nil {
			_ = json.Unmarshal(blob, &pc)
		}
		if err := config.ValidateProviderConfig(r.Name, pc); err != nil {
			jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		pc = config.ApplyProviderDefaults(r.Name, pc)
		vendor, _ := config.ProviderVendorByID(pc.VendorID)
		out = append(out, map[string]any{
			"id":                r.ID,
			"scope":             r.LegacyScope(),
			"scopeId":           r.LegacyScopeID(),
			"name":              r.Name,
			"profileId":         pc.ProfileID,
			"vendorId":          pc.VendorID,
			"vendorDisplayName": vendor.DisplayName,
			"displayName":       pc.DisplayName,
			"apiBase":           pc.APIBase,
			"apiKey":            maskAPIKey(pc.APIKey),
			"apiType":           pc.APIType,
			"authType":          pc.AuthType,
			"models":            pc.Models,
			"updatedAt":         r.UpdatedAt,
		})
	}
	jsonResponse(w, http.StatusOK, map[string]any{"providers": out, "scope": sc, "scopeId": scopeID})
}

type writeProviderRequest struct {
	Scope       string              `json:"scope"`
	ScopeID     string              `json:"scopeId"`
	Name        string              `json:"name"`
	ProfileID   string              `json:"profileId"`
	VendorID    string              `json:"vendorId"`
	DisplayName string              `json:"displayName"`
	APIBase     string              `json:"apiBase"`
	APIKey      string              `json:"apiKey"`
	APIType     string              `json:"apiType"`
	AuthType    string              `json:"authType"`
	Models      []config.ModelEntry `json:"models,omitempty"`
}

func (s *Server) handleCreateProvider(w http.ResponseWriter, r *http.Request) {
	if !s.requireWritable(w, r) {
		return
	}
	var req writeProviderRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	vendor, ok := config.ProviderVendorByID(req.VendorID)
	if !ok {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"error": "vendorId required or unknown"})
		return
	}
	if !config.ProviderVendorAllowed(vendor.ID) {
		jsonResponse(w, http.StatusForbidden, map[string]any{"error": "provider vendor is not allowed"})
		return
	}
	sc, scopeID := req.Scope, req.ScopeID
	if sc == "" {
		sc, scopeID = scopeFromQuery(r)
	}
	if !s.authorizeScope(w, r, sc, scopeID, scopeWrite) {
		return
	}
	profileID := req.ProfileID
	if profileID == "" {
		profileID = req.Name
	}
	if profileID == "" {
		id, err := config.GenerateProfileID(vendor.ID, func(candidate string) bool {
			return s.providerProfileIDExists(r.Context(), candidate)
		})
		if err != nil {
			jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		profileID = id
	}
	if s.providerProfileIDExists(r.Context(), profileID) {
		jsonResponse(w, http.StatusConflict, map[string]any{"error": "provider profileId already exists"})
		return
	}
	displayName := req.DisplayName
	if displayName == "" {
		displayName = vendor.DisplayName
	}
	pcfg := config.ProviderConfig{
		VendorID:    vendor.ID,
		ProfileID:   profileID,
		DisplayName: displayName,
		APIBase:     req.APIBase,
		APIKey:      req.APIKey,
		APIType:     req.APIType,
		AuthType:    req.AuthType,
		Models:      req.Models,
	}
	pcfg = config.ApplyProviderDefaults(profileID, pcfg)
	if err := scope.SaveProviderByScope(r.Context(), s.dataStore, sc, scopeID, profileID, pcfg); err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	s.invalidateScope(sc, scopeID)
	jsonResponse(w, http.StatusOK, map[string]any{"ok": true, "profileId": profileID})
}

func (s *Server) providerProfileIDExists(ctx context.Context, profileID string) bool {
	rows, err := s.dataStore.QueryAllConfigs(ctx, store.KindProvider)
	if err != nil {
		return false
	}
	for _, row := range rows {
		if row.Name == profileID {
			return true
		}
	}
	return false
}

func (s *Server) handleUpdateProvider(w http.ResponseWriter, r *http.Request) {
	if !s.requireWritable(w, r) {
		return
	}
	id := r.PathValue("id")
	rec, err := s.dataStore.GetConfig(r.Context(), id)
	if err != nil || rec == nil || rec.Kind != store.KindProvider {
		jsonResponse(w, http.StatusNotFound, map[string]any{"error": "not found"})
		return
	}
	if !s.authorizeScope(w, r, rec.LegacyScope(), rec.LegacyScopeID(), scopeWrite) {
		return
	}
	var req writeProviderRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	pc := config.ProviderConfig{}
	if blob, err := json.Marshal(rec.Data); err == nil {
		_ = json.Unmarshal(blob, &pc)
	}
	if err := config.ValidateProviderConfig(rec.Name, pc); err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if req.ProfileID != "" && req.ProfileID != rec.Name {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"error": "profileId cannot be changed"})
		return
	}
	if req.Name != "" && req.Name != rec.Name {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"error": "name cannot be changed"})
		return
	}
	if req.VendorID != "" && !strings.EqualFold(req.VendorID, pc.VendorID) {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"error": "vendorId cannot be changed"})
		return
	}
	if req.DisplayName != "" {
		pc.DisplayName = req.DisplayName
	}
	// Patch — preserve apiKey when caller sent the masked sentinel.
	if req.APIBase != "" {
		pc.APIBase = req.APIBase
	}
	if req.APIKey != "" && !isMaskedSecret(req.APIKey) {
		pc.APIKey = req.APIKey
	}
	if req.APIType != "" {
		pc.APIType = req.APIType
	}
	if req.AuthType != "" {
		pc.AuthType = req.AuthType
	}
	// `models` is sent as the full desired set on every PUT (the dialog
	// is the source of truth) — overwrite even when the array is empty so
	// "remove last model" actually persists.
	if req.Models != nil {
		pc.Models = req.Models
	}
	pc = config.ApplyProviderDefaults(rec.Name, pc)
	if err := scope.SaveProviderByScope(r.Context(), s.dataStore, rec.LegacyScope(), rec.LegacyScopeID(), rec.Name, pc); err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	s.invalidateScope(rec.LegacyScope(), rec.LegacyScopeID())
	jsonResponse(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleDeleteProvider(w http.ResponseWriter, r *http.Request) {
	if !s.requireWritable(w, r) {
		return
	}
	id := r.PathValue("id")
	rec, err := s.dataStore.GetConfig(r.Context(), id)
	if err != nil || rec == nil || rec.Kind != store.KindProvider {
		jsonResponse(w, http.StatusNotFound, map[string]any{"error": "not found"})
		return
	}
	if !s.authorizeScope(w, r, rec.LegacyScope(), rec.LegacyScopeID(), scopeWrite) {
		return
	}
	if err := s.dataStore.DeleteConfig(r.Context(), id); err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	s.invalidateScope(rec.LegacyScope(), rec.LegacyScopeID())
	jsonResponse(w, http.StatusOK, map[string]any{"ok": true})
}

// --- Channels ---

func (s *Server) handleListScopedChannels(w http.ResponseWriter, r *http.Request) {
	sc, scopeID := scopeFromQuery(r)
	if !s.authorizeScope(w, r, sc, scopeID, scopeRead) {
		return
	}
	uid, aid := scope.OwnershipFromScope(sc, scopeID)
	rows, err := s.dataStore.ListChannels(r.Context(), uid, aid)
	if err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		out = append(out, map[string]any{
			"id":            r.ID,
			"scope":         r.LegacyScope(),
			"scopeId":       r.LegacyScopeID(),
			"type":          r.Type,
			"enabled":       r.Enabled,
			"botToken":      maskAPIKey(r.BotToken),
			"appToken":      maskAPIKey(r.AppToken),
			"credentialKey": r.AccountID,
			"updatedAt":     r.UpdatedAt,
		})
	}
	jsonResponse(w, http.StatusOK, map[string]any{"channels": out, "scope": sc, "scopeId": scopeID})
}

type writeChannelRequest struct {
	Scope         string `json:"scope"`
	ScopeID       string `json:"scopeId"`
	Type          string `json:"type"`
	Enabled       bool   `json:"enabled"`
	BotToken      string `json:"botToken"`
	AppToken      string `json:"appToken,omitempty"`
	CredentialKey string `json:"credentialKey,omitempty"`
}

// credentialKeyFor derives a stable lookup handle from the channel's
// credentials. For bot-token channels we use the last 12 chars (matches
// how Telegram / Discord bot tokens are recognizable); falls back to the
// caller-supplied key when it's already populated.
func credentialKeyFor(channelType, botToken, callerKey string) string {
	if callerKey != "" {
		return callerKey
	}
	if botToken == "" {
		return ""
	}
	if len(botToken) <= 12 {
		return botToken
	}
	return botToken[len(botToken)-12:]
}

func (s *Server) handleCreateScopedChannel(w http.ResponseWriter, r *http.Request) {
	if !s.requireWritable(w, r) {
		return
	}
	var req writeChannelRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if req.Type == "" {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"error": "type required"})
		return
	}
	sc, scopeID := req.Scope, req.ScopeID
	if sc == "" {
		sc, scopeID = scopeFromQuery(r)
	}
	if !s.authorizeScope(w, r, sc, scopeID, scopeWrite) {
		return
	}
	credKey := credentialKeyFor(req.Type, req.BotToken, req.CredentialKey)
	uid, aid := scope.OwnershipFromScope(sc, scopeID)
	if err := s.assertChannelCredentialUnique(r, req.Type, credKey, "", uid, aid); err != nil {
		jsonResponse(w, http.StatusConflict, map[string]any{"error": err.Error()})
		return
	}
	cc := config.ChannelConfig{
		Enabled:  req.Enabled,
		BotToken: req.BotToken,
		AppToken: req.AppToken,
	}
	if err := scope.SaveChannelByScope(r.Context(), s.dataStore, sc, scopeID, req.Type, credKey, req.Enabled, cc); err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	s.invalidateScope(sc, scopeID)
	if req.Enabled {
		if rec, _ := s.dataStore.LookupChannel(r.Context(), req.Type, credKey); rec != nil {
			s.hotRegisterChannel(*rec)
		}
	}
	jsonResponse(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleUpdateScopedChannel(w http.ResponseWriter, r *http.Request) {
	if !s.requireWritable(w, r) {
		return
	}
	id := r.PathValue("id")
	rec, err := s.dataStore.GetChannel(r.Context(), id)
	if err != nil || rec == nil {
		jsonResponse(w, http.StatusNotFound, map[string]any{"error": "not found"})
		return
	}
	if !s.authorizeScope(w, r, rec.LegacyScope(), rec.LegacyScopeID(), scopeWrite) {
		return
	}
	var req writeChannelRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	cc := decodeChannelConfigFromRecord(rec)
	if req.BotToken != "" && !isMaskedSecret(req.BotToken) {
		cc.BotToken = req.BotToken
		if acct, ok := cc.Accounts[rec.AccountID]; ok {
			acct.BotToken = req.BotToken
			cc.Accounts[rec.AccountID] = acct
		}
	}
	if req.AppToken != "" && !isMaskedSecret(req.AppToken) {
		cc.AppToken = req.AppToken
	}
	enabled := req.Enabled
	credKey := credentialKeyFor(rec.Type, cc.BotToken, req.CredentialKey)
	if credKey != rec.AccountID {
		if err := s.assertChannelCredentialUnique(r, rec.Type, credKey, rec.ID, rec.UserID, rec.AgentID); err != nil {
			jsonResponse(w, http.StatusConflict, map[string]any{"error": err.Error()})
			return
		}
	}
	if rec.AccountID != credKey {
		if err := s.dataStore.DeleteChannel(r.Context(), rec.ID); err != nil {
			jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
	}
	if err := scope.SaveChannelByScope(r.Context(), s.dataStore, rec.LegacyScope(), rec.LegacyScopeID(), rec.Type, credKey, enabled, cc); err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	s.invalidateScope(rec.LegacyScope(), rec.LegacyScopeID())
	if enabled {
		if updated, _ := s.dataStore.LookupChannel(r.Context(), rec.Type, credKey); updated != nil {
			s.hotRegisterChannel(*updated)
		}
	}
	jsonResponse(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleDeleteScopedChannel(w http.ResponseWriter, r *http.Request) {
	if !s.requireWritable(w, r) {
		return
	}
	id := r.PathValue("id")
	rec, err := s.dataStore.GetChannel(r.Context(), id)
	if err != nil || rec == nil {
		jsonResponse(w, http.StatusNotFound, map[string]any{"error": "not found"})
		return
	}
	if !s.authorizeScope(w, r, rec.LegacyScope(), rec.LegacyScopeID(), scopeWrite) {
		return
	}
	if err := s.dataStore.DeleteChannel(r.Context(), id); err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	s.invalidateScope(rec.LegacyScope(), rec.LegacyScopeID())
	s.hotUnregisterChannel(rec.Type, rec.AccountID)
	jsonResponse(w, http.StatusOK, map[string]any{"ok": true})
}

// decodeChannelConfigFromRecord — local mirror of gateway.decodeChannelConfig
// so this package doesn't need to import gateway.
func decodeChannelConfigFromRecord(rec *store.ChannelRecord) config.ChannelConfig {
	cc := config.ChannelConfig{
		Enabled:  rec.Enabled,
		BotToken: rec.BotToken,
		AppToken: rec.AppToken,
	}
	if blob, err := json.Marshal(rec.Data); err == nil && len(blob) > 0 {
		_ = json.Unmarshal(blob, &cc)
	}
	if rec.AccountID != "" {
		cc.Accounts = map[string]config.AccountConfig{
			rec.AccountID: {
				BotToken:    rec.BotToken,
				BaseURL:     rec.BaseURL,
				UserID:      rec.PlatformUserID,
				EncryptKey:  rec.EncryptKey,
				UseLongConn: rec.UseLongConn,
			},
		}
	}
	cc.Enabled = rec.Enabled
	return cc
}

// assertChannelCredentialUnique enforces the soft uniqueness invariant the
// schema doesn't have a DB constraint for: two rows with the same
// (kind="channel", credential_key) would race in the inbound dispatcher
// — only one row is returned and which one is undefined.
//
// "Same logical row" exemptions:
//   - excludeID matches: the update path; we're rewriting the row in place
//   - same (kind, user_id, agent_id, name): the upsert path; the
//     connect handler is reconnecting the SAME bot to the SAME (user,
//     agent) it was bound to before. SaveChannel's ON CONFLICT will
//     just refresh the row, no race.
//
// callerUserID / callerAgentID are the (user_id, agent_id) of the row
// the caller is about to write — passing empty strings preserves the
// stricter "global uniqueness" semantics for callers that don't have
// that context handy.
func (s *Server) assertChannelCredentialUnique(r *http.Request, channelType, credKey, excludeID string, callerUserID, callerAgentID string) error {
	if credKey == "" {
		return nil
	}
	existing, err := s.dataStore.LookupChannel(r.Context(), channelType, credKey)
	if err != nil {
		return nil // not-found is fine; other errors get bubbled by the caller
	}
	if existing == nil || existing.ID == excludeID {
		return nil
	}
	// Same caller reconnecting the same bot to the same agent — the
	// upsert path will refresh the existing row, not create a new one.
	if existing.UserID == callerUserID &&
		existing.AgentID == callerAgentID &&
		existing.Type == channelType {
		return nil
	}
	// Surface where the conflict actually lives so the operator knows
	// where to disconnect first instead of staring at a generic message.
	scopeHint := existing.LegacyScope()
	if existing.AgentID != "" {
		scopeHint = "agent " + existing.AgentID
	} else if existing.UserID != "" {
		scopeHint = "user " + existing.UserID
	}
	return fmt.Errorf("this bot is already connected at %s — disconnect it there first", scopeHint)
}

// invalidateOwner is the (userID, agentID) form of invalidateScope —
// preferred for code that's already speaking the new ownership idiom.
// Falls through to invalidateScope so the cache topology stays
// consistent regardless of which entry point the caller used.
func (s *Server) invalidateOwner(userID, agentID string) {
	sc, scopeID := scope.ScopeFromOwnership(userID, agentID)
	// "user-agent" doesn't exist in invalidateScope's switch — for
	// per-(user, agent) writes, dropping the user's cached UserSpace
	// is the right behavior, so map it to scope=user.
	if sc == "user-agent" {
		sc, scopeID = scope.User, userID
	}
	s.invalidateScope(sc, scopeID)
}

// invalidateScope drops cached UserSpaces affected by a scope-level
// write. System changes touch every loaded space; user changes touch one.
func (s *Server) invalidateScope(sc, scopeID string) {
	if s.userResolver == nil {
		return
	}
	type globalInvalidator interface{ ReloadAgents() error }
	type userInvalidator interface{ InvalidateUser(string) }
	type agentInvalidator interface{ InvalidateAgent(string) }
	type gatewayConfigInvalidator interface{ InvalidateGatewayConfig() }
	switch sc {
	case scope.System:
		if r, ok := s.userResolver.(gatewayConfigInvalidator); ok {
			r.InvalidateGatewayConfig()
		}
		if r, ok := s.userResolver.(globalInvalidator); ok {
			_ = r.ReloadAgents()
		}
	case scope.User:
		if r, ok := s.userResolver.(userInvalidator); ok {
			r.InvalidateUser(scopeID)
		}
	case scope.Agent:
		// Agent-scoped writes (provider, channel, setting) affect every
		// cached UserSpace that holds the agent — owner plus any foreign
		// caller that lazy-attached it via EnsureAgent. InvalidateAgent
		// walks the registry and drops them all; falling back to the
		// owner-only invalidate keeps behavior consistent for resolvers
		// that don't implement the newer hook.
		if r, ok := s.userResolver.(agentInvalidator); ok {
			r.InvalidateAgent(scopeID)
			return
		}
		ctx := context.Background()
		if all, err := s.dataStore.ListAllAgents(ctx); err == nil {
			for _, ar := range all {
				if ar.ID == scopeID {
					if r, ok := s.userResolver.(userInvalidator); ok {
						r.InvalidateUser(ar.UserID)
					}
					return
				}
			}
		}
	}
}

// hotRegisterChannel asks the gateway to start the channel adapter for
// `rec` immediately. Best-effort — no-op when the resolver doesn't
// implement the hook (e.g. in tests with a stub resolver).
func (s *Server) hotRegisterChannel(rec store.ChannelRecord) {
	if s.userResolver == nil {
		return
	}
	type channelRegistrar interface {
		RegisterChannel(rec store.ChannelRecord) error
	}
	if r, ok := s.userResolver.(channelRegistrar); ok {
		if err := r.RegisterChannel(rec); err != nil {
			slog.Warn("hot-register channel failed", "type", rec.Type, "error", err)
		}
		return
	}
	type chanRegistrar interface {
		RegisterChannelFromConfig(rec store.ConfigRecord) error
	}
	if r, ok := s.userResolver.(chanRegistrar); ok {
		legacy := store.ConfigRecord{
			ID:            rec.ID,
			Kind:          store.KindChannel,
			Scope:         rec.LegacyScope(),
			UserID:        rec.UserID,
			AgentID:       rec.AgentID,
			Name:          rec.Type,
			Enabled:       rec.Enabled,
			CredentialKey: rec.AccountID,
		}
		if err := r.RegisterChannelFromConfig(legacy); err != nil {
			// Don't fail the request — the row is saved, the next
			// process restart will pick it up. But surface the error
			// in logs so an obviously-broken bot token is debuggable.
			slog.Warn("hot-register channel failed", "type", rec.Type, "error", err)
		}
	}
}

// hotUnregisterChannel — paired with hotRegisterChannel for delete paths.
func (s *Server) hotUnregisterChannel(channelType, accountID string) {
	if s.userResolver == nil {
		return
	}
	type chanUnregistrar interface {
		UnregisterChannel(channelType, accountID string)
	}
	if r, ok := s.userResolver.(chanUnregistrar); ok {
		r.UnregisterChannel(channelType, accountID)
	}
}
