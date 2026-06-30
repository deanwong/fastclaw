package setup

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/agent"
	"github.com/fastclaw-ai/fastclaw/internal/auth"
	"github.com/fastclaw-ai/fastclaw/internal/config"
	"github.com/fastclaw-ai/fastclaw/internal/logx"
	"github.com/fastclaw-ai/fastclaw/internal/skills"
	"github.com/fastclaw-ai/fastclaw/internal/store"
	"github.com/fastclaw-ai/fastclaw/internal/users"
)

// --- Skills ---

func (s *Server) handleListSkills(w http.ResponseWriter, r *http.Request) {
	skillsDir, err := config.SkillsDir()
	if err != nil {
		jsonResponse(w, http.StatusOK, []any{})
		return
	}
	// Hydrate from the workspace store first so pods that didn't handle the
	// original install still see the skill bundle. Pass the bundled skill
	// names as the keep-local list so an empty OSS response never causes
	// us to prune builtin skills. No-op when no workspace store is configured
	// (local mode) or nothing is mirrored yet.
	if s.usesWorkspaceSkillBundles() {
		if err := skills.HydrateSkillsDown(
			r.Context(), s.workspaceStore, skills.GlobalSkillOwner, skillsDir,
			agent.BundledSkillNames()...,
		); err != nil {
			logx.Warn(r.Context(), "failed to hydrate global skills from workspace store", "error", err)
		}
	}
	out := scanSkillsDir(skillsDir)
	if out == nil {
		jsonResponse(w, http.StatusOK, []any{})
		return
	}
	for _, entry := range out {
		entry["scope"] = "global"
	}
	jsonResponse(w, http.StatusOK, out)
}

func (s *Server) handleListUserSkills(w http.ResponseWriter, r *http.Request) {
	uid := s.effectiveUserID(r)
	if uid == "" {
		jsonResponse(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "unauthorized"})
		return
	}
	userSkillsDir, err := config.UserSkillsDir(uid)
	if err != nil {
		jsonResponse(w, http.StatusOK, []any{})
		return
	}
	if s.usesWorkspaceSkillBundles() {
		if err := skills.HydrateSkillsDown(r.Context(), s.workspaceStore, skills.UserSkillOwner(uid), userSkillsDir); err != nil {
			logx.Warn(r.Context(), "failed to hydrate user skills from workspace store",
				"user", uid, "error", err)
		}
	}
	out := scanSkillsDir(userSkillsDir)
	if out == nil {
		jsonResponse(w, http.StatusOK, []any{})
		return
	}
	for _, entry := range out {
		entry["scope"] = "user"
	}
	jsonResponse(w, http.StatusOK, out)
}

type installedSkillInfo struct {
	Name            string          `json:"name"`
	Description     string          `json:"description"`
	Location        string          `json:"location"`
	Type            string          `json:"type"`
	EnvSpec         any             `json:"envSpec,omitempty"`
	Scope           string          `json:"scope"`
	Effective       bool            `json:"effective"`
	InstalledScopes []string        `json:"installedScopes"`
	CanConfigure    bool            `json:"canConfigure"`
	CanDelete       bool            `json:"canDelete"`
	Actions         map[string]bool `json:"actions,omitempty"`
	Raw             map[string]any  `json:"-"`
}

type installedSkillsPermissions struct {
	CanInstallAgent  bool `json:"canInstallAgent"`
	CanInstallUser   bool `json:"canInstallUser"`
	CanInstallGlobal bool `json:"canInstallGlobal"`
	CanUploadAgent   bool `json:"canUploadAgent"`
	CanUploadUser    bool `json:"canUploadUser"`
	CanUploadGlobal  bool `json:"canUploadGlobal"`
}

type installedSkillsResponse struct {
	Skills          []installedSkillInfo       `json:"skills"`
	InstalledScopes map[string][]string        `json:"installedScopes"`
	Targets         []string                   `json:"targets"`
	Permissions     installedSkillsPermissions `json:"permissions"`
}

func (s *Server) handleListInstalledSkills(w http.ResponseWriter, r *http.Request) {
	resp, ok := s.installedSkillsForRequest(w, r, "")
	if !ok {
		return
	}
	jsonResponse(w, http.StatusOK, resp)
}

func (s *Server) handleListAgentInstalledSkills(w http.ResponseWriter, r *http.Request) {
	agentID := r.PathValue("id")
	resp, ok := s.installedSkillsForRequest(w, r, agentID)
	if !ok {
		return
	}
	jsonResponse(w, http.StatusOK, resp)
}

func (s *Server) handleDownloadInstalledSkill(w http.ResponseWriter, r *http.Request) {
	scope := strings.TrimSpace(strings.ToLower(r.PathValue("scope")))
	name := r.PathValue("name")
	agentID := strings.TrimSpace(r.URL.Query().Get("agent"))
	if !validSkillPathName(name) {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid skill name"})
		return
	}
	dir, ok := s.installedSkillDownloadDir(w, r, scope, agentID)
	if !ok {
		return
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

	archiveName := name + ".zip"
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", attachmentDisposition(archiveName))
	if err := writeSkillDirZip(w, skillDir, name); err != nil {
		// Headers may already be committed; log and let the client see the
		// truncated download rather than appending JSON to the zip stream.
		logx.Warn(r.Context(), "failed to zip installed skill", "scope", scope, "agent", agentID, "skill", name, "error", err)
	}
}

func (s *Server) handleDownloadAgentInstalledSkill(w http.ResponseWriter, r *http.Request) {
	r.SetPathValue("scope", skillInstallScopeAgent)
	s.handleDownloadInstalledSkill(w, r)
}

func (s *Server) installedSkillDownloadDir(w http.ResponseWriter, r *http.Request, scope, agentID string) (string, bool) {
	if scope == "" {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "scope required"})
		return "", false
	}
	ident, ok := auth.FromContext(r.Context())
	if !ok || ident.EffectiveUserID() == "" {
		jsonResponse(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "unauthorized"})
		return "", false
	}
	switch scope {
	case skillInstallScopeAgent:
		if agentID == "" {
			agentID = strings.TrimSpace(r.PathValue("id"))
		}
		if agentID == "" {
			jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "agent scope requires agent"})
			return "", false
		}
		if !s.requireAgentReadable(w, r, agentID) {
			return "", false
		}
		homePath, err := config.AgentHomeDir(agentID)
		if err != nil {
			jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
			return "", false
		}
		dir := filepath.Join(homePath, "skills")
		if s.usesWorkspaceSkillBundles() {
			if err := skills.HydrateSkillsDown(r.Context(), s.workspaceStore, agentID, dir); err != nil {
				logx.Warn(r.Context(), "failed to hydrate agent skill before download", "agent", agentID, "error", err)
			}
		}
		return dir, true
	case skillInstallScopeUser:
		uid := ident.EffectiveUserID()
		dir, err := config.UserSkillsDir(uid)
		if err != nil {
			jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
			return "", false
		}
		if s.usesWorkspaceSkillBundles() {
			if err := skills.HydrateSkillsDown(r.Context(), s.workspaceStore, skills.UserSkillOwner(uid), dir); err != nil {
				logx.Warn(r.Context(), "failed to hydrate user skill before download", "user", uid, "error", err)
			}
		}
		return dir, true
	case skillInstallScopeGlobal:
		dir, err := config.SkillsDir()
		if err != nil {
			jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
			return "", false
		}
		if s.usesWorkspaceSkillBundles() {
			if err := skills.HydrateSkillsDown(r.Context(), s.workspaceStore, skills.GlobalSkillOwner, dir, agent.BundledSkillNames()...); err != nil {
				logx.Warn(r.Context(), "failed to hydrate global skill before download", "error", err)
			}
		}
		return dir, true
	default:
		jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": fmt.Sprintf("invalid skill scope %q", scope)})
		return "", false
	}
}

func (s *Server) installedSkillsForRequest(w http.ResponseWriter, r *http.Request, agentID string) (installedSkillsResponse, bool) {
	ident, ok := auth.FromContext(r.Context())
	if !ok || ident.EffectiveUserID() == "" {
		jsonResponse(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "unauthorized"})
		return installedSkillsResponse{}, false
	}
	if agentID != "" && !s.requireAgentReadable(w, r, agentID) {
		return installedSkillsResponse{}, false
	}

	cfg, err := s.loadUserConfig(r)
	if err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return installedSkillsResponse{}, false
	}
	if agentID != "" {
		ensureAgentSkillEntries(r.Context(), s.dataStore, agentID, &cfg.Skills)
	}

	disabled := agent.DisabledSkillsForAgent(agentID, config.SkillsConfig{}, cfg.Skills)
	layers := s.installedSkillLayers(r, agentID)
	installedByName := map[string]map[string]bool{}
	effective := map[string]installedSkillInfo{}
	for _, layer := range layers {
		for _, entry := range scanSkillsDir(layer.dir) {
			name, _ := entry["name"].(string)
			if name == "" || disabled[name] {
				continue
			}
			if installedByName[name] == nil {
				installedByName[name] = map[string]bool{}
			}
			installedByName[name][layer.scope] = true
			if _, exists := effective[name]; exists {
				continue
			}
			effective[name] = installedInfoFromEntry(entry, layer.scope)
		}
	}

	scopeMap := map[string][]string{}
	for name, scopes := range installedByName {
		scopeMap[name] = orderedScopes(scopes)
	}

	names := make([]string, 0, len(effective))
	for name := range effective {
		names = append(names, name)
	}
	sort.Strings(names)
	perms := s.skillTargetPermissions(r, agentID)
	out := make([]installedSkillInfo, 0, len(names))
	for _, name := range names {
		info := effective[name]
		info.InstalledScopes = scopeMap[name]
		info.Effective = true
		info.CanConfigure = canConfigureSkillScope(info.Scope, perms)
		info.CanDelete = canDeleteSkillScope(info.Scope, perms)
		info.Actions = map[string]bool{
			"configure": info.CanConfigure,
			"delete":    info.CanDelete,
			"download":  true,
		}
		out = append(out, info)
	}

	return installedSkillsResponse{
		Skills:          out,
		InstalledScopes: scopeMap,
		Targets:         skillInstallTargets(perms, agentID != ""),
		Permissions:     perms,
	}, true
}

func ensureAgentSkillEntries(ctx context.Context, st store.Store, agentID string, cfg *config.SkillsCfg) {
	if st == nil || agentID == "" || cfg == nil {
		return
	}
	if cfg.AgentEntries == nil {
		cfg.AgentEntries = map[string]map[string]config.SkillEntryCfg{}
	}
	if _, ok := cfg.AgentEntries[agentID]; ok {
		return
	}
	rec, err := st.GetConfigByName(ctx, store.KindSetting, "", agentID, "skills.entries")
	if err != nil || rec == nil || len(rec.Data) == 0 {
		return
	}
	blob, _ := json.Marshal(rec.Data)
	var entries map[string]config.SkillEntryCfg
	if json.Unmarshal(blob, &entries) == nil && len(entries) > 0 {
		cfg.AgentEntries[agentID] = entries
	}
}

type installedSkillLayer struct {
	scope string
	dir   string
}

func (s *Server) installedSkillLayers(r *http.Request, agentID string) []installedSkillLayer {
	uid := s.effectiveUserID(r)
	layers := []installedSkillLayer{}
	if agentID != "" {
		if homePath, err := config.AgentHomeDir(agentID); err == nil {
			dir := filepath.Join(homePath, "skills")
			if s.usesWorkspaceSkillBundles() {
				if err := skills.HydrateSkillsDown(r.Context(), s.workspaceStore, agentID, dir); err != nil {
					logx.Warn(r.Context(), "failed to hydrate agent skills from workspace store",
						"agent", agentID, "error", err)
				}
			}
			layers = append(layers, installedSkillLayer{scope: "agent", dir: dir})
		}
	}
	if uid != "" {
		dir, err := config.UserSkillsDir(uid)
		if err != nil {
			return layers
		}
		if s.usesWorkspaceSkillBundles() {
			if err := skills.HydrateSkillsDown(r.Context(), s.workspaceStore, skills.UserSkillOwner(uid), dir); err != nil {
				logx.Warn(r.Context(), "failed to hydrate user skills from workspace store",
					"user", uid, "error", err)
			}
		}
		layers = append(layers, installedSkillLayer{scope: "user", dir: dir})
	}
	if dir, err := config.SkillsDir(); err == nil {
		if s.usesWorkspaceSkillBundles() {
			if err := skills.HydrateSkillsDown(
				r.Context(), s.workspaceStore, skills.GlobalSkillOwner, dir,
				agent.BundledSkillNames()...,
			); err != nil {
				logx.Warn(r.Context(), "failed to hydrate global skills from workspace store", "error", err)
			}
		}
		layers = append(layers, installedSkillLayer{scope: "global", dir: dir})
	}
	return layers
}

func installedInfoFromEntry(entry map[string]any, scope string) installedSkillInfo {
	info := installedSkillInfo{
		Name:        stringValue(entry["name"]),
		Description: stringValue(entry["description"]),
		Location:    stringValue(entry["location"]),
		Type:        stringValue(entry["type"]),
		Scope:       scope,
		Raw:         entry,
	}
	if v, ok := entry["envSpec"]; ok {
		info.EnvSpec = v
	}
	return info
}

func stringValue(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func orderedScopes(scopes map[string]bool) []string {
	out := []string{}
	for _, scope := range []string{"agent", "user", "global"} {
		if scopes[scope] {
			out = append(out, scope)
		}
	}
	return out
}

func (s *Server) skillTargetPermissions(r *http.Request, agentID string) installedSkillsPermissions {
	ident, ok := auth.FromContext(r.Context())
	if !ok || ident.ReadOnly() {
		return installedSkillsPermissions{}
	}
	canUser := ident.EffectiveUserID() != "" && ident.Role != users.RoleAppUser
	canGlobal := ident.CanAdminPlatform()
	canAgent := false
	if agentID != "" {
		canAgent = s.callerOwnsAgent(r, agentID)
	}
	return installedSkillsPermissions{
		CanInstallAgent:  canAgent,
		CanInstallUser:   canUser,
		CanInstallGlobal: canGlobal,
		CanUploadAgent:   canAgent,
		CanUploadUser:    canUser,
		CanUploadGlobal:  canGlobal,
	}
}

func skillInstallTargets(perms installedSkillsPermissions, agentContext bool) []string {
	targets := []string{}
	if agentContext && perms.CanInstallAgent {
		targets = append(targets, "agent")
	}
	if perms.CanInstallUser {
		targets = append(targets, "user")
	}
	if perms.CanInstallGlobal {
		targets = append(targets, "global")
	}
	return targets
}

func canConfigureSkillScope(scope string, perms installedSkillsPermissions) bool {
	switch scope {
	case "agent":
		return perms.CanInstallAgent
	case "user":
		return perms.CanInstallUser
	case "global":
		return perms.CanInstallGlobal
	default:
		return false
	}
}

func canDeleteSkillScope(scope string, perms installedSkillsPermissions) bool {
	return canConfigureSkillScope(scope, perms)
}

func writeSkillDirZip(w io.Writer, skillDir, skillName string) error {
	zw := zip.NewWriter(w)

	wrapper := filepath.ToSlash(skillName) + "/"
	err := filepath.WalkDir(skillDir, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == skillDir {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(skillDir, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(filepath.Clean(rel))
		if rel == "." || strings.HasPrefix(rel, "../") || filepath.IsAbs(rel) {
			return nil
		}
		name := wrapper + rel
		if entry.IsDir() {
			hdr := &zip.FileHeader{
				Name:     name + "/",
				Method:   zip.Store,
				Modified: fileModTime(info),
			}
			_, err := zw.CreateHeader(hdr)
			return err
		}
		hdr := &zip.FileHeader{
			Name:     name,
			Method:   zip.Deflate,
			Modified: fileModTime(info),
		}
		out, err := zw.CreateHeader(hdr)
		if err != nil {
			return err
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		_, err = io.Copy(out, in)
		return err
	})
	if closeErr := zw.Close(); err == nil {
		err = closeErr
	}
	return err
}

func fileModTime(info os.FileInfo) time.Time {
	if info == nil || info.ModTime().IsZero() {
		return time.Unix(0, 0)
	}
	return info.ModTime()
}

func (s *Server) handleDeleteSkill(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !validSkillPathName(name) {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid skill name"})
		return
	}
	skillsDir, err := config.SkillsDir()
	if err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	// Remove from the workspace store first so a failed remote delete cannot
	// rehydrate the skill after this pod drops its local cache.
	if s.usesWorkspaceSkillBundles() {
		if derr := skills.DeleteSkill(r.Context(), s.workspaceStore, skills.GlobalSkillOwner, name); derr != nil {
			jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": derr.Error()})
			return
		}
	}
	skillPath := filepath.Join(skillsDir, name)
	if err := os.RemoveAll(skillPath); err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if err := os.RemoveAll(filepath.Join(skillsDir, "..", ".skill-drafts", name)); err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	jsonResponse(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleDeleteUserSkill(w http.ResponseWriter, r *http.Request) {
	if !s.requireWritable(w, r) {
		return
	}
	uid := s.effectiveUserID(r)
	if uid == "" {
		jsonResponse(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "unauthorized"})
		return
	}
	name := r.PathValue("name")
	if !validSkillPathName(name) {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid skill name"})
		return
	}
	userSkillsDir, err := config.UserSkillsDir(uid)
	if err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if s.usesWorkspaceSkillBundles() {
		if derr := skills.DeleteSkill(r.Context(), s.workspaceStore, skills.UserSkillOwner(uid), name); derr != nil {
			jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": derr.Error()})
			return
		}
	}
	if err := os.RemoveAll(filepath.Join(userSkillsDir, name)); err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if err := os.RemoveAll(filepath.Join(userSkillsDir, "..", ".skill-drafts", name)); err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	jsonResponse(w, http.StatusOK, map[string]any{"ok": true})
}

// handleListAgentSkills lists every skill the agent actually sees at
// runtime — the three layers the skill loader merges, with the innermost
// layer winning when names collide:
//
//   - "agent":  ~/.fastclaw/agents/<id>/agent/skills/  (Layer 1)
//   - "user":   ~/.fastclaw/users/<uid>/skills/         (Layer 1.3)
//   - "global": ~/.fastclaw/skills/                     (Layer 2/3)
//
// Each entry carries a `scope` field so the UI can badge "agent" /
// "user" / "global" and gate destructive actions (only agent-scope is
// deletable from this dialog). Previously this endpoint only walked
// Layer 1, which made user-scoped installs (the path skill-creator
// uses by default, for instance) invisible — the agent loaded them at
// chat time but no UI could see, configure, or remove them.
func (s *Server) handleListAgentSkills(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	resp, ok := s.installedSkillsForRequest(w, r, id)
	if !ok {
		return
	}
	jsonResponse(w, http.StatusOK, resp.Skills)
}

func validSkillPathName(name string) bool {
	if name != strings.TrimSpace(name) {
		return false
	}
	if name == "" || name == "." || name == ".." {
		return false
	}
	if filepath.IsAbs(name) || strings.ContainsAny(name, `/\`) {
		return false
	}
	return true
}

// scanSkillsDir reads every SKILL.md under dir and returns the list of
// {name, description, location, type, envSpec?} entries the admin UI
// renders. Shared between the global /api/skills and the per-agent
// /api/agents/{id}/skills paths so frontmatter parsing (description,
// envSpec) stays consistent — earlier the two handlers drifted, with
// the agent-scoped one falling back to "first non-# line" which then
// surfaced the literal `---` frontmatter delimiter as the description.
func scanSkillsDir(dir string) []map[string]any {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []map[string]any
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		skillPath := filepath.Join(dir, name, "SKILL.md")
		desc := ""
		var envSpec []agent.SkillEnvSpec
		if data, readErr := os.ReadFile(skillPath); readErr == nil {
			fm, body := agent.SplitSkillFrontmatter(data)
			if fm != nil {
				if fm.Description != "" {
					desc = fm.Description
				}
				// Top-level `env:` shortcut wins; fall back to the
				// namespaced metadata.fastclaw|openclaw.env form.
				if len(fm.Env) > 0 {
					envSpec = fm.Env
				} else if meta := agent.ParseSkillMetadata(&fm.Metadata); meta != nil && meta.Meta() != nil {
					envSpec = meta.Meta().Env
				}
			}
			if desc == "" {
				for _, line := range strings.SplitN(body, "\n", 5) {
					line = strings.TrimSpace(line)
					if line != "" && !strings.HasPrefix(line, "#") {
						desc = line
						break
					}
				}
			}
		}
		entryOut := map[string]any{
			"name":        name,
			"description": desc,
			"location":    filepath.Join(dir, name),
			"type":        "skill",
		}
		if len(envSpec) > 0 {
			entryOut["envSpec"] = envSpec
		}
		out = append(out, entryOut)
	}
	return out
}

// handleDeleteAgentSkill removes a skill from an agent's own home dir
// only. Global/shared skills are untouched.
func (s *Server) handleDeleteAgentSkill(w http.ResponseWriter, r *http.Request) {
	if !s.requireWritable(w, r) {
		return
	}
	id := r.PathValue("id")
	name := r.PathValue("name")
	if !validSkillPathName(name) {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid skill name"})
		return
	}
	// Mutation — owner-only. Identity.CanAccessAgent is a
	// deferred-true for session callers and would let anyone delete
	// skills off any agent.
	if s.requireAgentOwner(w, r, id) == nil {
		return
	}
	homePath, err := config.AgentHomeDir(id)
	if err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	// Delete from the workspace store first so other pods cannot rehydrate a
	// skill this pod already removed locally.
	if s.usesWorkspaceSkillBundles() {
		if derr := skills.DeleteSkill(r.Context(), s.workspaceStore, id, name); derr != nil {
			jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": derr.Error()})
			return
		}
	}
	skillPath := filepath.Join(homePath, "skills", name)
	if err := os.RemoveAll(skillPath); err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if err := os.RemoveAll(filepath.Join(homePath, ".skill-drafts", name)); err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	// Hot-reload the agent so the removed skill drops out of its context.
	if ag := s.resolveAgent(r, id); ag != nil {
		ag.ReloadWorkspaceFiles()
	}
	jsonResponse(w, http.StatusOK, map[string]any{"ok": true})
}
