package setup

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/fastclaw-ai/fastclaw/internal/agent"
	"github.com/fastclaw-ai/fastclaw/internal/auth"
	"github.com/fastclaw-ai/fastclaw/internal/config"
	"github.com/fastclaw-ai/fastclaw/internal/logx"
	"github.com/fastclaw-ai/fastclaw/internal/skills"
)

// Skill packs are named, agent-selectable, agent-read-only skill sets.
// The reserved id "global" is the default pack and maps to the existing
// ~/.fastclaw/skills/ (owner _global) with zero migration. Only platform
// admins create/edit packs (decision #3); agent owners merely select them
// (see handlers_agents pack-selection endpoints). See
// docs/project/skill-pack-design.md.

type skillPackInfo struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	SkillCount  int    `json:"skillCount"`
	Reserved    bool   `json:"reserved"` // true for the built-in "global" pack
}

// handleListSkillPacks returns every known pack: the reserved "global"
// pack plus each id in the registry (SkillsCfg.Packs), enriched with the
// on-disk skill count. Any pack dir that exists on disk but is missing
// from the registry is surfaced too, so an admin who created packs before
// this metadata layer landed still sees them.
func (s *Server) handleListSkillPacks(w http.ResponseWriter, r *http.Request) {
	packs, err := s.collectSkillPacks(r)
	if err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	jsonResponse(w, http.StatusOK, map[string]any{"ok": true, "packs": packs})
}

// collectSkillPacks assembles the full pack list (reserved "global" +
// registry + on-disk) enriched with skill counts, sorted global-first
// then alphabetical. Shared by the pack list endpoint and the agent
// pack-selection GET so both surface the same catalog.
func (s *Server) collectSkillPacks(r *http.Request) ([]skillPackInfo, error) {
	cfg, err := s.loadUserConfig(r)
	if err != nil {
		return nil, err
	}

	ids := map[string]bool{"global": true}
	for id := range cfg.Skills.Packs {
		if validPackID(id) {
			ids[id] = true
		}
	}
	// Fold in any on-disk pack dirs not yet in the registry.
	for _, id := range s.diskPackIDs(r) {
		ids[id] = true
	}

	out := make([]skillPackInfo, 0, len(ids))
	for id := range ids {
		meta := cfg.Skills.Packs[id]
		info := skillPackInfo{
			ID:          id,
			Title:       meta.Title,
			Description: meta.Description,
			SkillCount:  s.packSkillCount(r, id),
			Reserved:    id == "global",
		}
		if info.Title == "" && id == "global" {
			info.Title = "Global"
		}
		out = append(out, info)
	}
	sort.Slice(out, func(i, j int) bool {
		// Keep "global" first, then alphabetical.
		if out[i].ID == "global" != (out[j].ID == "global") {
			return out[i].ID == "global"
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// diskPackIDs lists pack ids that have a directory under <root>/packs/.
func (s *Server) diskPackIDs(r *http.Request) []string {
	root, err := config.WorkspaceRootDir()
	if err != nil {
		return nil
	}
	entries, err := os.ReadDir(filepath.Join(root, "packs"))
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() && validPackID(e.Name()) {
			out = append(out, e.Name())
		}
	}
	return out
}

// packSkillCount counts skills in a pack, hydrating from the workspace
// store first so a pod that didn't handle the upload still counts them.
func (s *Server) packSkillCount(r *http.Request, id string) int {
	dir, err := config.PackSkillsDir(id)
	if err != nil {
		return 0
	}
	if s.usesWorkspaceSkillBundles() {
		keep := []string(nil)
		if id == "global" {
			keep = agent.BundledSkillNames()
		}
		if herr := skills.HydrateSkillsDown(r.Context(), s.workspaceStore, skills.PackSkillOwner(id), dir, keep...); herr != nil {
			logx.Warn(r.Context(), "hydrate pack for count failed", "pack", id, "error", herr)
		}
	}
	return len(scanSkillsDir(dir))
}

func (s *Server) handleCreateSkillPack(w http.ResponseWriter, r *http.Request) {
	if !s.requirePlatformAdmin(w, r) {
		return
	}
	var req struct {
		ID          string `json:"id"`
		Title       string `json:"title"`
		Description string `json:"description"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid request"})
		return
	}
	req.ID = strings.TrimSpace(req.ID)
	if !validPackID(req.ID) {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid pack id (lowercase alphanumeric + hyphens)"})
		return
	}
	if req.ID == "global" {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": `"global" is the reserved default pack and cannot be created`})
		return
	}

	cfg, err := s.loadUserConfig(r)
	if err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if cfg.Skills.Packs == nil {
		cfg.Skills.Packs = map[string]config.SkillPackCfg{}
	}
	if _, exists := cfg.Skills.Packs[req.ID]; exists {
		jsonResponse(w, http.StatusConflict, map[string]any{"ok": false, "error": "pack already exists"})
		return
	}
	cfg.Skills.Packs[req.ID] = config.SkillPackCfg{Title: req.Title, Description: req.Description}
	if err := s.saveUserConfig(r, cfg); err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	// Create the on-disk dir up front so the pack is immediately visible
	// even before any skill is added to it.
	if dir, derr := config.PackSkillsDir(req.ID); derr == nil {
		_ = os.MkdirAll(dir, 0o755)
	}
	s.invalidateUser(s.effectiveUserID(r))
	jsonResponse(w, http.StatusOK, map[string]any{"ok": true, "id": req.ID})
}

func (s *Server) handleUpdateSkillPack(w http.ResponseWriter, r *http.Request) {
	if !s.requirePlatformAdmin(w, r) {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if !validPackID(id) || id == "global" {
		// global's metadata isn't editable here — it's the implicit
		// default with no user-facing registry row.
		jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid or reserved pack id"})
		return
	}
	var req struct {
		Title       string `json:"title"`
		Description string `json:"description"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid request"})
		return
	}
	cfg, err := s.loadUserConfig(r)
	if err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if cfg.Skills.Packs == nil {
		cfg.Skills.Packs = map[string]config.SkillPackCfg{}
	}
	cfg.Skills.Packs[id] = config.SkillPackCfg{Title: req.Title, Description: req.Description}
	if err := s.saveUserConfig(r, cfg); err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	s.invalidateUser(s.effectiveUserID(r))
	jsonResponse(w, http.StatusOK, map[string]any{"ok": true, "id": id})
}

func (s *Server) handleDeleteSkillPack(w http.ResponseWriter, r *http.Request) {
	if !s.requirePlatformAdmin(w, r) {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if !validPackID(id) {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid pack id"})
		return
	}
	if id == "global" {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": `the reserved "global" pack cannot be deleted`})
		return
	}

	// Remove the workspace-store bundles first so a sibling pod cannot
	// rehydrate the pack after this pod clears its local dir.
	if s.usesWorkspaceSkillBundles() {
		names, lerr := skills.ListRemoteSkillBundles(r.Context(), s.workspaceStore, skills.PackSkillOwner(id))
		if lerr != nil {
			jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": lerr.Error()})
			return
		}
		for _, name := range names {
			if derr := skills.DeleteSkill(r.Context(), s.workspaceStore, skills.PackSkillOwner(id), name); derr != nil {
				jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": derr.Error()})
				return
			}
		}
	}

	// Remove the on-disk pack dir (packs/<id>/, not just skills/).
	if root, rerr := config.WorkspaceRootDir(); rerr == nil {
		if err := os.RemoveAll(filepath.Join(root, "packs", id)); err != nil {
			jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
			return
		}
	}

	// Drop the registry metadata row.
	cfg, err := s.loadUserConfig(r)
	if err == nil && cfg.Skills.Packs != nil {
		if _, ok := cfg.Skills.Packs[id]; ok {
			delete(cfg.Skills.Packs, id)
			if serr := s.saveUserConfig(r, cfg); serr != nil {
				jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": serr.Error()})
				return
			}
		}
	}
	s.invalidateUser(s.effectiveUserID(r))
	jsonResponse(w, http.StatusOK, map[string]any{"ok": true})
}

// handleListSkillPackSkills lists the skills inside one pack. Readable by
// any authenticated user (so agent owners can inspect a pack before
// selecting it); mutation stays admin-only.
func (s *Server) handleListSkillPackSkills(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if !validPackID(id) {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid pack id"})
		return
	}
	dir, err := config.PackSkillsDir(id)
	if err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if s.usesWorkspaceSkillBundles() {
		keep := []string(nil)
		if id == "global" {
			keep = agent.BundledSkillNames()
		}
		if herr := skills.HydrateSkillsDown(r.Context(), s.workspaceStore, skills.PackSkillOwner(id), dir, keep...); herr != nil {
			logx.Warn(r.Context(), "hydrate pack skills failed", "pack", id, "error", herr)
		}
	}
	out := scanSkillsDir(dir)
	if out == nil {
		out = []map[string]any{}
	}
	for _, entry := range out {
		entry["scope"] = "pack"
		entry["pack"] = id
	}
	jsonResponse(w, http.StatusOK, map[string]any{"ok": true, "pack": id, "skills": out})
}

// handleDeleteSkillPackSkill removes one skill from a pack (admin-only).
func (s *Server) handleDeleteSkillPackSkill(w http.ResponseWriter, r *http.Request) {
	if !s.requirePlatformAdmin(w, r) {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	name := r.PathValue("name")
	if !validPackID(id) {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid pack id"})
		return
	}
	if !validSkillPathName(name) {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid skill name"})
		return
	}
	dir, err := config.PackSkillsDir(id)
	if err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	// Remove from the workspace store first so no sibling pod rehydrates
	// it after this pod drops the local copy.
	if s.usesWorkspaceSkillBundles() {
		if derr := skills.DeleteSkill(r.Context(), s.workspaceStore, skills.PackSkillOwner(id), name); derr != nil {
			jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": derr.Error()})
			return
		}
	}
	if err := os.RemoveAll(filepath.Join(dir, name)); err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	jsonResponse(w, http.StatusOK, map[string]any{"ok": true})
}

// handleDownloadSkillPackSkill streams one pack skill as a zip.
func (s *Server) handleDownloadSkillPackSkill(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	name := r.PathValue("name")
	if !validPackID(id) {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid pack id"})
		return
	}
	if !validSkillPathName(name) {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid skill name"})
		return
	}
	dir, err := config.PackSkillsDir(id)
	if err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if s.usesWorkspaceSkillBundles() {
		keep := []string(nil)
		if id == "global" {
			keep = agent.BundledSkillNames()
		}
		if herr := skills.HydrateSkillsDown(r.Context(), s.workspaceStore, skills.PackSkillOwner(id), dir, keep...); herr != nil {
			logx.Warn(r.Context(), "hydrate pack skill before download failed", "pack", id, "error", herr)
		}
	}
	skillDir := filepath.Join(dir, name)
	if _, err := os.Stat(filepath.Join(skillDir, "SKILL.md")); err != nil {
		if os.IsNotExist(err) {
			jsonResponse(w, http.StatusNotFound, map[string]any{"ok": false, "error": "skill not found"})
			return
		}
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", attachmentDisposition(name+".zip"))
	if err := writeSkillDirZip(w, skillDir, name); err != nil {
		logx.Warn(r.Context(), "failed to zip pack skill", "pack", id, "skill", name, "error", err)
	}
}

// requirePlatformAdmin gates a handler on platform-admin. Writes a 401/403
// response and returns false when the caller isn't authorized.
func (s *Server) requirePlatformAdmin(w http.ResponseWriter, r *http.Request) bool {
	if !s.requireWritable(w, r) {
		return false
	}
	ident, ok := auth.FromContext(r.Context())
	if !ok {
		jsonResponse(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "unauthorized"})
		return false
	}
	if !ident.CanAdminPlatform() {
		jsonResponse(w, http.StatusForbidden, map[string]any{"ok": false, "error": "platform admin required"})
		return false
	}
	return true
}

// requirePlatformAdminRead gates a read-only handler on platform-admin.
// Unlike requirePlatformAdmin it does NOT require write access, so a
// super_admin browsing in actAs (read-only) mode can still view pack
// usage/impact without being able to mutate.
func (s *Server) requirePlatformAdminRead(w http.ResponseWriter, r *http.Request) bool {
	ident, ok := auth.FromContext(r.Context())
	if !ok {
		jsonResponse(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "unauthorized"})
		return false
	}
	if !ident.CanAdminPlatform() {
		jsonResponse(w, http.StatusForbidden, map[string]any{"ok": false, "error": "platform admin required"})
		return false
	}
	return true
}

// packAgentRef identifies one agent that has selected a given pack.
type packAgentRef struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	UserID string `json:"userId"`
}

// agentsUsingPack queries the agent_skill_packs relation table for the
// agents whose selection includes packID, then joins to agent records for
// display names. Powers the admin delete-impact check so an admin sees who
// is affected before removing a pack.
func (s *Server) agentsUsingPack(r *http.Request, packID string) ([]packAgentRef, error) {
	ids, err := s.dataStore.AgentsUsingSkillPack(r.Context(), packID)
	if err != nil {
		return nil, err
	}
	matched := make(map[string]bool, len(ids))
	for _, aid := range ids {
		matched[aid] = true
	}
	if len(matched) == 0 {
		return []packAgentRef{}, nil
	}
	// Join to agent records for display names. ListAllAgents is one query;
	// filtering in-memory keeps this a single round-trip.
	agents, err := s.dataStore.ListAllAgents(r.Context())
	if err != nil {
		return nil, err
	}
	out := make([]packAgentRef, 0, len(matched))
	for i := range agents {
		if matched[agents[i].ID] {
			out = append(out, packAgentRef{
				ID:     agents[i].ID,
				Name:   agents[i].Name,
				UserID: agents[i].UserID,
			})
			delete(matched, agents[i].ID)
		}
	}
	// Any ids still in matched reference agents that no longer exist (row
	// outlived the agent). Surface them by id so the count stays honest.
	for id := range matched {
		out = append(out, packAgentRef{ID: id})
	}
	sort.Slice(out, func(i, j int) bool {
		if (out[i].Name == "") != (out[j].Name == "") {
			return out[i].Name != "" // named agents first
		}
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// handleListSkillPackAgents returns the agents that currently select a
// pack (admin-only, read-only). Admins call this before deleting a pack
// to gauge the blast radius.
func (s *Server) handleListSkillPackAgents(w http.ResponseWriter, r *http.Request) {
	if !s.requirePlatformAdminRead(w, r) {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if !validPackID(id) {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid pack id"})
		return
	}
	agents, err := s.agentsUsingPack(r, id)
	if err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	jsonResponse(w, http.StatusOK, map[string]any{"ok": true, "pack": id, "agents": agents})
}

// agentSelectedExtraPacks reads an agent's EXTRA skill-pack selection from
// the agent_skill_packs relation table, in selection order. The reserved
// "global" pack is never included — it loads unconditionally — so an empty
// result means "global only".
func (s *Server) agentSelectedExtraPacks(r *http.Request, agentID string) ([]string, error) {
	packs, err := s.dataStore.ListAgentSkillPacks(r.Context(), agentID)
	if err != nil {
		return nil, err
	}
	if packs == nil {
		packs = []string{}
	}
	return packs, nil
}

// handleGetAgentSkillPacks returns the pack catalog plus this agent's
// current ordered selection. Readable by anyone who can read the agent
// (owners inspect before editing; chat viewers see what's loaded).
func (s *Server) handleGetAgentSkillPacks(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	rec, err := s.dataStore.GetAgent(r.Context(), id)
	if err != nil || rec == nil {
		jsonResponse(w, http.StatusNotFound, map[string]any{"ok": false, "error": "not found"})
		return
	}
	if !s.canReadAgentRecord(r, rec) {
		jsonResponse(w, http.StatusForbidden, map[string]any{"ok": false, "error": "not your agent"})
		return
	}
	available, cerr := s.collectSkillPacks(r)
	if cerr != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": cerr.Error()})
		return
	}
	// selected carries only the EXTRA packs (the relation-table rows). The
	// reserved "global" pack is never listed here — it's surfaced in
	// `available` with reserved=true and always loads, so the frontend
	// renders it as a locked, always-on row the owner cannot toggle.
	selected, serr := s.agentSelectedExtraPacks(r, id)
	if serr != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": serr.Error()})
		return
	}
	jsonResponse(w, http.StatusOK, map[string]any{
		"ok":        true,
		"available": available,
		"selected":  selected,
	})
}

// handleSetAgentSkillPacks persists an agent's ordered EXTRA pack
// selection into the agent_skill_packs relation table. Owner-gated
// (selection is an owner decision, decision #3). The reserved "global"
// pack is stripped from the request if present — it always loads and
// cannot be selected or deselected — so an empty list means "global
// only". Order is preserved and drives later-wins precedence in the
// loader.
func (s *Server) handleSetAgentSkillPacks(w http.ResponseWriter, r *http.Request) {
	if !s.requireWritable(w, r) {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	rec := s.requireAgentOwner(w, r, id)
	if rec == nil {
		return
	}
	var req struct {
		Packs []string `json:"packs"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid request"})
		return
	}
	// Validate + de-dupe while preserving first-seen order. Unknown ids
	// are rejected so a typo can't silently drop a pack from the agent.
	known, cerr := s.collectSkillPacks(r)
	if cerr != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": cerr.Error()})
		return
	}
	knownIDs := make(map[string]bool, len(known))
	for _, p := range known {
		knownIDs[p.ID] = true
	}
	seen := map[string]bool{}
	packs := make([]string, 0, len(req.Packs))
	for _, raw := range req.Packs {
		pid := strings.TrimSpace(raw)
		// "global" is the reserved base pack — it always loads and can't be
		// selected or deselected. Silently drop it so a frontend that echoes
		// the full available list (including the locked global row) doesn't
		// error and doesn't persist a redundant entry.
		if pid == "global" {
			continue
		}
		if !validPackID(pid) {
			jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid pack id: " + raw})
			return
		}
		if !knownIDs[pid] {
			jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "unknown pack: " + pid})
			return
		}
		if seen[pid] {
			continue
		}
		seen[pid] = true
		packs = append(packs, pid)
	}

	// Persist the extra-pack selection into the relation table. An empty
	// list clears every row (agent falls back to global only). Order is
	// preserved via the row position column.
	if err := s.dataStore.ReplaceAgentSkillPacks(r.Context(), id, packs); err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	// Hot-apply: drop the cached UserSpace so the next resolve re-reads
	// the row, then reload the live agent so packs move in/out of context.
	s.invalidateUser(rec.UserID)
	if ag := s.resolveAgent(r, id); ag != nil {
		ag.ReloadWorkspaceFiles()
	}
	jsonResponse(w, http.StatusOK, map[string]any{"ok": true, "selected": packs})
}
