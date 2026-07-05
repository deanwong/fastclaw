package setup

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/fastclaw-ai/fastclaw/internal/auth"
	"github.com/fastclaw-ai/fastclaw/internal/config"
	"github.com/fastclaw-ai/fastclaw/internal/skills"
	"github.com/fastclaw-ai/fastclaw/internal/store"
	"github.com/fastclaw-ai/fastclaw/internal/users"
)

var (
	installFromSkillHub = skills.InstallFromSkillHub
	skillHubDetail      = skills.SkillHubDetail
	installFromGitHub   = skills.InstallFromGitHubRepo
	installFromClawHub  = skills.InstallFromClawHub
	searchSkillsSh      = skills.SearchSkillsSh
	installFromSkillsSh = skills.InstallFromSkillsSh
	installAutoSkill    = skills.InstallAuto
)

// handleInstallSkill installs a skill from the configured registry. Body:
//
//	{
//	  "source":  "skillhub" | "skillssh" | "clawhub" | "github" | "" (auto),
//	  "name":    "<skill slug / folder name>",
//	  "skillId": "<skills.sh folder id>" (optional, internet registry mode only),
//	  "repo":    "owner/repo"  (github; also skills.sh source when skillId is set),
//	  "scope":   "agent" | "user" | "global" (optional; defaults to
//	                           "agent" when agent is set, otherwise "global"
//	                           for backward compatibility),
//	  "agent":  "<agent-id>"  (optional; if set, install into the agent's own
//	                           skills dir and hot-reload it)
//	}
//
// Global installs require the local/admin user — cloud users cannot modify
// shared skills through this endpoint. User installs land in the caller's
// per-user skill bucket.
func (s *Server) handleInstallSkill(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Source  string `json:"source"`
		Name    string `json:"name"`
		Skill   string `json:"skill"` // legacy alias for "name"
		SkillID string `json:"skillId"`
		Repo    string `json:"repo"`
		Scope   string `json:"scope"`
		Agent   string `json:"agent"`
		Pack    string `json:"pack"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid request"})
		return
	}
	if req.Name == "" {
		req.Name = req.Skill
	}
	if req.Name == "" && req.Repo == "" {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "name or repo required"})
		return
	}

	target, ok := s.resolveSkillInstallTarget(w, r, req.Scope, req.Agent, req.Pack)
	if !ok {
		return
	}
	stageDir, cleanup, err := createSkillStageDir(target.dir)
	if err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	defer cleanup()

	var workcode string
	if skills.UseSkillHubRegistry() {
		workcode, err = s.skillHubWorkcodeForRequest(r)
		if err != nil {
			jsonResponse(w, http.StatusForbidden, map[string]any{"ok": false, "error": err.Error()})
			return
		}
	}
	result, err := runInstall(r.Context(), req.Source, req.Name, req.SkillID, req.Repo, workcode, stageDir)
	if err != nil {
		slog.Warn("skill install failed",
			"source", req.Source, "name", req.Name, "skillId", req.SkillID,
			"repo", req.Repo, "registry", skills.RegistryMode(), "error", err)
		jsonResponse(w, http.StatusNotFound, map[string]any{"ok": false, "error": err.Error()})
		return
	}

	committed, err := commitStagedSkill(target.dir, result.Name, stageDir)
	if err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}

	// Mirror the installed skill bundle to the shared workspace store only
	// after the local swap succeeds. If publish fails, restore the old local
	// tree before returning so the agent does not observe a half-upgrade.
	if s.usesWorkspaceSkillBundles() && result != nil && result.Name != "" {
		if _, uerr := skills.PublishSkillBundle(r.Context(), s.workspaceStore, target.owner, result.Name, target.dir, skills.BundleSource{Type: result.Source, Version: result.Version}); uerr != nil {
			errMsg := "publish skill bundle: " + uerr.Error()
			if rerr := committed.Rollback(); rerr != nil {
				errMsg += "; local rollback failed: " + rerr.Error()
			}
			jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": errMsg})
			return
		}
	}
	if err := committed.Finalize(); err != nil {
		slog.Warn("remove previous skill backup failed", "skill", result.Name, "path", committed.backupDir, "error", err)
	}
	result.InstalledAt = committed.FinalDir

	if target.scope == skillInstallScopeAgent {
		if ag := s.resolveAgent(r, target.agentID); ag != nil {
			ag.ReloadWorkspaceFiles()
		}
	}

	slog.Info("skill installed",
		"source", result.Source, "name", result.Name,
		"version", result.Version, "path", result.InstalledAt,
		"scope", target.scope, "agent", target.agentID, "user", target.userID)
	jsonResponse(w, http.StatusOK, map[string]any{
		"ok":          true,
		"source":      result.Source,
		"name":        result.Name,
		"version":     result.Version,
		"installedAt": result.InstalledAt,
		"scope":       target.scope,
		"files":       result.FilesWritten,
	})
}

const (
	skillInstallScopeAgent  = "agent"
	skillInstallScopeUser   = "user"
	skillInstallScopeGlobal = "global"
	skillInstallScopePack   = "pack"
)

type setupSkillInstallTarget struct {
	scope   string
	dir     string
	owner   string
	agentID string
	userID  string
	packID  string
}

// resolveSkillInstallTarget enforces the mutation and target-scope rules
// shared by registry installs and zip uploads, then returns the local disk
// directory and workspace-store owner namespace for the requested scope.
func (s *Server) resolveSkillInstallTarget(w http.ResponseWriter, r *http.Request, requestedScope, agentID, packID string) (setupSkillInstallTarget, bool) {
	if !s.requireWritable(w, r) {
		return setupSkillInstallTarget{}, false
	}

	scope, err := normalizeSkillInstallScope(requestedScope, agentID, packID)
	if err != nil {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return setupSkillInstallTarget{}, false
	}

	ident, ok := auth.FromContext(r.Context())
	if !ok {
		jsonResponse(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "unauthorized"})
		return setupSkillInstallTarget{}, false
	}

	switch scope {
	case skillInstallScopeAgent:
		// Owner-only — Identity.CanAccessAgent is a deferred-true for
		// session callers, so without an explicit owner check anyone
		// could push a skill into anyone else's agent home dir.
		if s.requireAgentOwner(w, r, agentID) == nil {
			return setupSkillInstallTarget{}, false
		}
		// agents.id is globally unique, so the home dir doesn't need a
		// user namespace — owner check happens upstream of this call.
		homePath, err := config.AgentHomeDir(agentID)
		if err != nil {
			jsonResponse(w, http.StatusForbidden, map[string]any{"ok": false, "error": fmt.Sprintf("resolve agent home: %v", err)})
			return setupSkillInstallTarget{}, false
		}
		dir := filepath.Join(homePath, "skills")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": fmt.Sprintf("create agent skills dir: %v", err)})
			return setupSkillInstallTarget{}, false
		}
		return setupSkillInstallTarget{scope: scope, dir: dir, owner: agentID, agentID: agentID}, true

	case skillInstallScopeUser:
		if ident.Role == users.RoleAppUser {
			jsonResponse(w, http.StatusForbidden, map[string]any{"ok": false, "error": "app_user cannot install user-scope skills"})
			return setupSkillInstallTarget{}, false
		}
		uid := ident.EffectiveUserID()
		if uid == "" {
			jsonResponse(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "unauthorized"})
			return setupSkillInstallTarget{}, false
		}
		dir, err := config.UserSkillsDir(uid)
		if err != nil {
			jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
			return setupSkillInstallTarget{}, false
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
			return setupSkillInstallTarget{}, false
		}
		return setupSkillInstallTarget{scope: scope, dir: dir, owner: skills.UserSkillOwner(uid), userID: uid}, true

	case skillInstallScopeGlobal:
		if !ident.CanAdminPlatform() {
			jsonResponse(w, http.StatusForbidden, map[string]any{"ok": false, "error": "platform admin required"})
			return setupSkillInstallTarget{}, false
		}
		dir, err := config.SkillsDir()
		if err != nil {
			jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
			return setupSkillInstallTarget{}, false
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
			return setupSkillInstallTarget{}, false
		}
		return setupSkillInstallTarget{scope: scope, dir: dir, owner: skills.GlobalSkillOwner}, true

	case skillInstallScopePack:
		// Packs share global's authorization model: platform admin only
		// (decision #3). The reserved id "global" resolves to the same
		// dir/owner as global scope, so this branch also cleanly handles
		// scope=pack&pack=global.
		if !ident.CanAdminPlatform() {
			jsonResponse(w, http.StatusForbidden, map[string]any{"ok": false, "error": "platform admin required"})
			return setupSkillInstallTarget{}, false
		}
		if !validPackID(packID) {
			jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid pack id"})
			return setupSkillInstallTarget{}, false
		}
		dir, err := config.PackSkillsDir(packID)
		if err != nil {
			jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
			return setupSkillInstallTarget{}, false
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
			return setupSkillInstallTarget{}, false
		}
		return setupSkillInstallTarget{scope: scope, dir: dir, owner: skills.PackSkillOwner(packID), packID: packID}, true

	default:
		jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid skill install scope"})
		return setupSkillInstallTarget{}, false
	}
}

func normalizeSkillInstallScope(requestedScope, agentID, packID string) (string, error) {
	scope := strings.TrimSpace(strings.ToLower(requestedScope))
	if scope == "" {
		if strings.TrimSpace(agentID) != "" {
			return skillInstallScopeAgent, nil
		}
		return skillInstallScopeGlobal, nil
	}
	switch scope {
	case skillInstallScopeAgent:
		if strings.TrimSpace(agentID) == "" {
			return "", fmt.Errorf("agent scope requires agent")
		}
		return scope, nil
	case skillInstallScopePack:
		if strings.TrimSpace(packID) == "" {
			return "", fmt.Errorf("pack scope requires pack")
		}
		return scope, nil
	case skillInstallScopeUser, skillInstallScopeGlobal:
		return scope, nil
	default:
		return "", fmt.Errorf("invalid skill install scope %q", requestedScope)
	}
}

// packIDRE matches valid skill-pack ids: lowercase alphanumeric plus
// hyphens, 1-64 chars, no leading/trailing hyphen. Mirrors the agent-name
// rule so pack ids can never collide with the `_`-prefixed store owner
// namespaces. "global" is a valid id (the reserved default pack).
var packIDRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,62}[a-z0-9])?$`)

// validPackID reports whether id is a well-formed skill-pack id.
func validPackID(id string) bool {
	return packIDRE.MatchString(strings.TrimSpace(id))
}

// runInstall dispatches to the configured skill registry.
func runInstall(ctx context.Context, source, name, skillID, repo, workcode, targetDir string) (*skills.Result, error) {
	if skills.UseSkillHubRegistry() {
		switch source {
		case "", "auto", "skillhub":
			if repo != "" {
				return nil, fmt.Errorf("github skill installs are disabled; use SkillHub")
			}
			return installFromSkillHub(ctx, name, "", workcode, targetDir)
		default:
			return nil, fmt.Errorf("unsupported skill source %q; use skillhub", source)
		}
	}

	switch source {
	case "github":
		if repo == "" {
			return nil, fmt.Errorf("source=github requires 'repo'")
		}
		return installFromGitHub(repo, name, targetDir)
	case "clawhub":
		return installFromClawHub(name, targetDir)
	case "skillssh", "skills.sh":
		if skillID != "" || repo != "" {
			if skillID == "" {
				return nil, fmt.Errorf("source=skills.sh with repo requires 'skillId'")
			}
			if repo == "" {
				return nil, fmt.Errorf("source=skills.sh with skillId requires 'repo'")
			}
			return installFromSkillsSh(skills.SkillsShResult{
				ID:      name,
				SkillID: skillID,
				Source:  repo,
			}, targetDir)
		}
		results, err := searchSkillsSh(name)
		if err != nil {
			return nil, err
		}
		pick := skills.PickSkillsShExact(results, name)
		if pick == nil || pick.SkillID != name {
			return nil, fmt.Errorf("skill %q not found on skills.sh", name)
		}
		return installFromSkillsSh(*pick, targetDir)
	case "", "auto":
		if skillID != "" || repo != "" {
			if skillID == "" || repo == "" {
				return nil, fmt.Errorf("selected skills.sh install requires both 'skillId' and 'repo'")
			}
			return installFromSkillsSh(skills.SkillsShResult{
				ID:      name,
				SkillID: skillID,
				Source:  repo,
			}, targetDir)
		}
		return installAutoSkill(name, targetDir)
	case "skillhub":
		return nil, fmt.Errorf("unsupported skill source %q; skill registry is internet, use auto, skills.sh, clawhub, or github", source)
	default:
		return nil, fmt.Errorf("unknown source %q", source)
	}
}

func (s *Server) skillHubWorkcodeForRequest(r *http.Request) (string, error) {
	ident, ok := auth.FromContext(r.Context())
	if !ok || ident.EffectiveUserID() == "" {
		return "", fmt.Errorf("unauthorized")
	}
	return s.skillHubWorkcodeForUser(r.Context(), ident.EffectiveUserID())
}

func (s *Server) skillHubWorkcodeForUser(ctx context.Context, userID string) (string, error) {
	if s.dataStore == nil {
		return "", fmt.Errorf("SkillHub requires enterprise user mapping")
	}
	rec, err := s.dataStore.GetExternalIdentityByUser(ctx, users.AuthSourceCorpGateway, userID)
	if err != nil {
		if err == store.ErrNotFound {
			return "", fmt.Errorf("当前用户没有企业工号映射，无法访问 SkillHub")
		}
		return "", fmt.Errorf("lookup enterprise workcode: %w", err)
	}
	if strings.TrimSpace(rec.ExternalID) == "" {
		return "", fmt.Errorf("当前用户没有企业工号映射，无法访问 SkillHub")
	}
	return strings.TrimSpace(rec.ExternalID), nil
}

// handleUploadSkill installs a skill from a user-supplied .zip file.
// Multipart POST: field `file` is the zip; optional `name` form field
// overrides the inferred skill folder name. Optional `?scope=agent|user|global`
// and `?agent=<id>` query params choose the same auth + target rules as
// handleInstallSkill. Omitting both remains a global upload for backward
// compatibility.
//
// Layout assumptions:
//   - Zip with a single common top-level directory (e.g. `my-skill/...`):
//     that dir becomes the skill folder name and its contents land
//     directly inside <target>/my-skill/.
//   - Zip without a common top-level (files at root): we wrap them in a
//     <target>/<name>/ folder, where <name> defaults to the upload's
//     filename minus extension and can be overridden by the `name` form
//     field.
//
// Zip-slip protection: every extracted file path is validated to stay
// under the chosen skill dir. Symlinks are skipped — Go's archive/zip
// doesn't auto-follow them but we also refuse to recreate them on disk.
func (s *Server) handleUploadSkill(w http.ResponseWriter, r *http.Request) {
	const maxUploadSize = 64 << 20 // 64 MiB
	agentID := r.URL.Query().Get("agent")
	scope := r.URL.Query().Get("scope")
	packID := r.URL.Query().Get("pack")
	target, ok := s.resolveSkillInstallTarget(w, r, scope, agentID, packID)
	if !ok {
		return
	}

	if err := r.ParseMultipartForm(maxUploadSize); err != nil {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	file, hdr, err := r.FormFile("file")
	if err != nil {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "file field required"})
		return
	}
	defer file.Close()

	if hdr.Size > maxUploadSize {
		jsonResponse(w, http.StatusRequestEntityTooLarge, map[string]any{"ok": false, "error": "zip too large"})
		return
	}

	stageDir, cleanup, err := createSkillStageDir(target.dir)
	if err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	defer cleanup()

	data, err := io.ReadAll(io.LimitReader(file, maxUploadSize+1))
	if err != nil {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if int64(len(data)) > maxUploadSize {
		jsonResponse(w, http.StatusRequestEntityTooLarge, map[string]any{"ok": false, "error": "zip too large"})
		return
	}

	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "not a valid zip: " + err.Error()})
		return
	}

	commonTop := detectCommonTopDir(zr.File)
	skillName := strings.TrimSpace(r.FormValue("name"))
	if skillName == "" {
		skillName = commonTop
	}
	if skillName == "" {
		base := filepath.Base(hdr.Filename)
		skillName = strings.TrimSuffix(base, filepath.Ext(base))
	}
	skillName = sanitizeSkillName(skillName)
	if skillName == "" {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "could not determine skill name"})
		return
	}

	stripPrefix := ""
	if commonTop != "" {
		// Zip already has a wrapping dir — strip it on extraction so
		// we don't end up with skill/skill/SKILL.md (works whether the
		// wrapper matches skillName or the user renamed via form field).
		stripPrefix = commonTop + "/"
	}

	// Validation: a valid skill MUST have a SKILL.md at its root. We
	// check this BEFORE creating any directories so a bad upload (e.g.
	// a zip of a session log, a random folder) doesn't pollute the
	// agent's skills dir. Match SKILL.md exactly (case-sensitive — the
	// runtime in agent/skills.go reads "SKILL.md").
	hasSkillMD := false
	for _, entry := range zr.File {
		if entry.FileInfo().IsDir() {
			continue
		}
		name := entry.Name
		if stripPrefix != "" && strings.HasPrefix(name, stripPrefix) {
			name = strings.TrimPrefix(name, stripPrefix)
		}
		if name == "SKILL.md" {
			hasSkillMD = true
			break
		}
	}
	if !hasSkillMD {
		jsonResponse(w, http.StatusBadRequest, map[string]any{
			"ok":    false,
			"error": "zip is not a valid skill: SKILL.md not found at the skill root",
		})
		return
	}
	if err := validateSkillZipLimits(zr.File, stripPrefix); err != nil {
		jsonResponse(w, http.StatusRequestEntityTooLarge, map[string]any{"ok": false, "error": err.Error()})
		return
	}

	skillDir := filepath.Join(stageDir, skillName)
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	skillDirAbs, err := filepath.Abs(filepath.Clean(skillDir))
	if err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}

	files := make([]string, 0, len(zr.File))

	for _, entry := range zr.File {
		name := entry.Name
		if stripPrefix != "" {
			if name == strings.TrimSuffix(stripPrefix, "/") || name == stripPrefix {
				continue
			}
			if !strings.HasPrefix(name, stripPrefix) {
				continue
			}
			name = strings.TrimPrefix(name, stripPrefix)
		}
		if name == "" {
			continue
		}
		// Reject any entry whose cleaned name escapes the skill dir.
		clean := filepath.Clean(name)
		if strings.HasPrefix(clean, "..") || filepath.IsAbs(clean) {
			slog.Warn("skipping unsafe zip entry", "name", entry.Name)
			continue
		}
		dest := filepath.Join(skillDirAbs, clean)
		destAbs, err := filepath.Abs(filepath.Clean(dest))
		if err != nil || (destAbs != skillDirAbs && !strings.HasPrefix(destAbs, skillDirAbs+string(os.PathSeparator))) {
			slog.Warn("skipping zip-slip entry", "name", entry.Name, "dest", destAbs)
			continue
		}
		// Reject symlinks — Go's archive/zip exposes them via mode bits.
		if entry.Mode()&os.ModeSymlink != 0 {
			slog.Warn("skipping symlink in zip", "name", entry.Name)
			continue
		}
		if entry.FileInfo().IsDir() {
			if err := os.MkdirAll(destAbs, 0o755); err != nil {
				jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
				return
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(destAbs), 0o755); err != nil {
			jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		rc, err := entry.Open()
		if err != nil {
			jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		out, err := os.OpenFile(destAbs, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
		if err != nil {
			rc.Close()
			jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		// Cap per-file copy too — defense in depth against zip bombs
		// after the outer 64MiB cap.
		if _, err := io.Copy(out, io.LimitReader(rc, maxUploadSize)); err != nil {
			rc.Close()
			out.Close()
			jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		rc.Close()
		out.Close()
		files = append(files, clean)
	}

	committed, err := commitStagedSkill(target.dir, skillName, stageDir)
	if err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}

	if s.usesWorkspaceSkillBundles() {
		if _, uerr := skills.PublishSkillBundle(r.Context(), s.workspaceStore, target.owner, skillName, target.dir, skills.BundleSource{Type: "upload"}); uerr != nil {
			errMsg := "publish skill bundle: " + uerr.Error()
			if rerr := committed.Rollback(); rerr != nil {
				errMsg += "; local rollback failed: " + rerr.Error()
			}
			jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": errMsg})
			return
		}
	}
	if err := committed.Finalize(); err != nil {
		slog.Warn("remove previous skill backup failed", "skill", skillName, "path", committed.backupDir, "error", err)
	}
	if target.scope == skillInstallScopeAgent {
		if ag := s.resolveAgent(r, target.agentID); ag != nil {
			ag.ReloadWorkspaceFiles()
		}
	}

	slog.Info("skill uploaded",
		"name", skillName, "scope", target.scope, "agent", target.agentID,
		"user", target.userID, "files", len(files), "path", committed.FinalDir)
	jsonResponse(w, http.StatusOK, map[string]any{
		"ok":          true,
		"source":      "upload",
		"name":        skillName,
		"installedAt": committed.FinalDir,
		"scope":       target.scope,
		"files":       files,
	})
}

func createSkillStageDir(targetDir string) (string, func(), error) {
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return "", nil, err
	}
	stageRoot := filepath.Join(filepath.Dir(targetDir), ".skill-stage")
	if err := os.MkdirAll(stageRoot, 0o755); err != nil {
		return "", nil, err
	}
	stage, err := os.MkdirTemp(stageRoot, "fastclaw-skill-stage-*")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() {
		_ = os.RemoveAll(stage)
	}
	return stage, cleanup, nil
}

type stagedSkillCommit struct {
	FinalDir  string
	backupDir string
}

func commitStagedSkill(targetDir, skillName, stageDir string) (*stagedSkillCommit, error) {
	if skillName == "" {
		return nil, fmt.Errorf("skill name required")
	}
	src := filepath.Join(stageDir, skillName)
	if _, err := os.Stat(filepath.Join(src, "SKILL.md")); err != nil {
		return nil, fmt.Errorf("staged skill %s missing SKILL.md: %w", skillName, err)
	}
	dst := filepath.Join(targetDir, skillName)
	backupDir := ""
	if _, err := os.Stat(dst); err == nil {
		var berr error
		backupDir, berr = reserveSkillBackupDir(targetDir)
		if berr != nil {
			return nil, berr
		}
		if err := os.Rename(dst, backupDir); err != nil {
			return nil, fmt.Errorf("backup existing skill %s: %w", skillName, err)
		}
	} else if !os.IsNotExist(err) {
		return nil, fmt.Errorf("stat existing skill %s: %w", skillName, err)
	}
	if err := os.Rename(src, dst); err != nil {
		if backupDir != "" {
			if rerr := os.Rename(backupDir, dst); rerr != nil {
				return nil, fmt.Errorf("commit staged skill %s: %w; restore previous skill failed: %v", skillName, err, rerr)
			}
		}
		return nil, fmt.Errorf("commit staged skill %s: %w", skillName, err)
	}
	return &stagedSkillCommit{FinalDir: dst, backupDir: backupDir}, nil
}

func reserveSkillBackupDir(targetDir string) (string, error) {
	stageRoot := filepath.Join(filepath.Dir(targetDir), ".skill-stage")
	if err := os.MkdirAll(stageRoot, 0o755); err != nil {
		return "", err
	}
	backupDir, err := os.MkdirTemp(stageRoot, "fastclaw-skill-backup-*")
	if err != nil {
		return "", err
	}
	if err := os.Remove(backupDir); err != nil {
		return "", err
	}
	return backupDir, nil
}

func (c *stagedSkillCommit) Rollback() error {
	if c == nil || c.FinalDir == "" {
		return nil
	}
	if err := os.RemoveAll(c.FinalDir); err != nil {
		return err
	}
	if c.backupDir == "" {
		return nil
	}
	if err := os.Rename(c.backupDir, c.FinalDir); err != nil {
		return err
	}
	c.backupDir = ""
	return nil
}

func (c *stagedSkillCommit) Finalize() error {
	if c == nil || c.backupDir == "" {
		return nil
	}
	err := os.RemoveAll(c.backupDir)
	if err == nil {
		c.backupDir = ""
	}
	return err
}

// detectCommonTopDir returns the shared first-path-segment across every
// zip entry, or "" if entries diverge or any entry sits at the zip root.
// Used to decide whether the user's upload already wraps its skill in a
// folder we should peel off (and reuse as the skill name).
func detectCommonTopDir(files []*zip.File) string {
	var top string
	for _, f := range files {
		n := f.Name
		if n == "" {
			continue
		}
		// macOS Finder zips include `__MACOSX/` metadata — ignore it
		// so its presence doesn't break common-top detection.
		if strings.HasPrefix(n, "__MACOSX/") {
			continue
		}
		idx := strings.Index(n, "/")
		if idx <= 0 {
			// file lives at zip root → there's no common top dir
			return ""
		}
		seg := n[:idx]
		if top == "" {
			top = seg
		} else if top != seg {
			return ""
		}
	}
	return top
}

// sanitizeSkillName strips path separators and other surprises from a
// user-supplied skill name, leaving a single safe directory component.
func sanitizeSkillName(name string) string {
	name = strings.TrimSpace(name)
	name = strings.TrimSuffix(name, "/")
	name = strings.TrimSuffix(name, "\\")
	// Take the last path segment in case the user typed a path.
	name = filepath.Base(name)
	if name == "." || name == ".." || name == "/" || name == "\\" {
		return ""
	}
	// Filter unsafe characters.
	var b strings.Builder
	for _, r := range name {
		switch {
		case r == '/' || r == '\\' || r == ':' || r == '\x00':
			continue
		default:
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(b.String())
}

// validateSkillZipLimits checks the normalized contents of an uploaded skill
// before extraction. This keeps pathological packages from creating thousands
// of local files only to be rejected later by bundle publishing.
func validateSkillZipLimits(files []*zip.File, stripPrefix string) error {
	var unpacked int64
	fileCount := 0
	for _, entry := range files {
		name := entry.Name
		if stripPrefix != "" {
			if name == strings.TrimSuffix(stripPrefix, "/") || name == stripPrefix {
				continue
			}
			if !strings.HasPrefix(name, stripPrefix) {
				continue
			}
			name = strings.TrimPrefix(name, stripPrefix)
		}
		if name == "" || entry.FileInfo().IsDir() || entry.Mode()&os.ModeSymlink != 0 {
			continue
		}
		clean := filepath.ToSlash(filepath.Clean(name))
		if strings.HasPrefix(clean, "..") || filepath.IsAbs(clean) {
			continue
		}
		if len(clean) > skills.MaxSkillPathBytes {
			return fmt.Errorf("skill file path too long: %d bytes > %d", len(clean), skills.MaxSkillPathBytes)
		}
		size := int64(entry.UncompressedSize64)
		if size > skills.MaxSkillFileBytes {
			return fmt.Errorf("skill file %s too large: %d bytes > %d", clean, size, skills.MaxSkillFileBytes)
		}
		if clean == "SKILL.md" && size > skills.MaxSkillMDBytes {
			return fmt.Errorf("SKILL.md too large: %d bytes > %d", size, skills.MaxSkillMDBytes)
		}
		fileCount++
		if fileCount > skills.MaxSkillFileCount {
			return fmt.Errorf("skill has too many files: %d > %d", fileCount, skills.MaxSkillFileCount)
		}
		unpacked += size
		if unpacked > skills.MaxSkillUnpackedBytes {
			return fmt.Errorf("skill unpacked size too large: %d bytes > %d", unpacked, skills.MaxSkillUnpackedBytes)
		}
	}
	return nil
}

// handleSearchSkills returns results from the configured registry.
// GET /api/skills/search?q=xxx&source=auto
func (s *Server) handleSearchSkills(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query().Get("q")
	source := r.URL.Query().Get("source")
	if source == "" {
		source = "auto"
	}

	if skills.UseSkillHubRegistry() {
		switch source {
		case "skillhub", "auto":
		default:
			jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "unsupported source; use skillhub"})
			return
		}
		workcode, err := s.skillHubWorkcodeForRequest(r)
		if err != nil {
			jsonResponse(w, http.StatusForbidden, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		results, err := skills.SearchSkillHub(r.Context(), query, workcode)
		if err != nil {
			slog.Warn("skillhub search failed",
				"query", query, "error", err)
			jsonResponse(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"source": "skillhub", "results": results})
		return
	}

	switch source {
	case "auto", "skillssh", "skills.sh":
		if strings.TrimSpace(query) == "" {
			jsonResponse(w, http.StatusOK, map[string]any{"source": "skillssh", "results": []skills.SkillHubResult{}})
			return
		}
		results, err := searchSkillsSh(query)
		if err != nil {
			slog.Warn("skills.sh search failed",
				"query", query, "error", err)
			jsonResponse(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		out := make([]skills.SkillHubResult, 0, len(results))
		for _, r := range results {
			out = append(out, skills.SkillHubResult{
				ID:          r.ID,
				SkillID:     r.SkillID,
				Name:        r.Name,
				Title:       r.Name,
				InstallName: r.SkillID,
				Source:      r.Source,
				Registry:    "internet",
				Channel:     "skills.sh",
				Installs:    r.Installs,
			})
		}
		jsonResponse(w, http.StatusOK, map[string]any{"source": "skillssh", "results": out})
	default:
		jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "unsupported source; use auto or skillssh"})
	}
}

// handleSkillPermissionApply returns the viewer permission request URL for SkillHub skills.
// GET /api/skills/permission/apply?skillId=xxx&name=yyy
func (s *Server) handleSkillPermissionApply(w http.ResponseWriter, r *http.Request) {
	skillID := strings.TrimSpace(r.URL.Query().Get("skillId"))
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	if skillID == "" && name == "" {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "skillId or name required"})
		return
	}
	baseURL := skills.SkillHubPermissionRequestURL()
	if baseURL == "" {
		jsonResponse(w, http.StatusNotFound, map[string]any{"ok": false, "error": "skillhub permission request url not configured"})
		return
	}
	u, err := url.Parse(baseURL)
	if err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": fmt.Sprintf("invalid skillhub permission request url: %v", err)})
		return
	}
	q := u.Query()
	if skillID != "" {
		q.Set("skillId", skillID)
	}
	if name != "" {
		q.Set("name", name)
	}
	u.RawQuery = q.Encode()
	jsonResponse(w, http.StatusOK, map[string]any{"ok": true, "url": u.String()})
}

// handleSkillDetail returns one registry record by id/name. SkillHub has a
// native detail endpoint; skills.sh does not, so in internet mode we search
// and pick the exact matching result.
// GET /api/skills/detail?source=auto&id=...&skillId=...&name=...&version=...
func (s *Server) handleSkillDetail(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	source := q.Get("source")
	if source == "" {
		source = "auto"
	}
	id := firstNonEmptyString(q.Get("id"), q.Get("name"), q.Get("skillId"))
	version := q.Get("version")
	if id == "" {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "id, name, or skillId required"})
		return
	}

	if skills.UseSkillHubRegistry() {
		switch source {
		case "skillhub", "auto", "":
		default:
			jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "unsupported source; use skillhub"})
			return
		}
		workcode, err := s.skillHubWorkcodeForRequest(r)
		if err != nil {
			jsonResponse(w, http.StatusForbidden, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		detail, err := skillHubDetail(r.Context(), id, version, workcode)
		if err != nil {
			slog.Warn("skillhub detail failed", "id", id, "version", version, "error", err)
			jsonResponse(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"ok": true, "source": "skillhub", "skill": detail})
		return
	}

	source, repo := normalizeSkillDetailSource(source, q.Get("repo"))
	switch source {
	case "auto", "skillssh", "skills.sh", "":
		query := firstNonEmptyString(q.Get("skillId"), q.Get("name"), q.Get("id"))
		results, err := searchSkillsSh(query)
		if err != nil {
			slog.Warn("skills.sh detail search failed", "query", query, "error", err)
			jsonResponse(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		pick := pickSkillsShDetail(results, q.Get("id"), q.Get("skillId"), q.Get("name"), repo)
		if pick == nil {
			jsonResponse(w, http.StatusNotFound, map[string]any{"ok": false, "error": "skill not found"})
			return
		}
		detail := skills.SkillHubResult{
			ID:          pick.ID,
			SkillID:     pick.SkillID,
			Name:        pick.Name,
			Title:       pick.Name,
			InstallName: pick.SkillID,
			Source:      pick.Source,
			Registry:    "internet",
			Channel:     "skills.sh",
			Installs:    pick.Installs,
		}
		jsonResponse(w, http.StatusOK, map[string]any{"ok": true, "source": "skillssh", "skill": detail})
	default:
		jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "unsupported source; use auto or skillssh"})
	}
}

func pickSkillsShDetail(results []skills.SkillsShResult, id, skillID, name, repo string) *skills.SkillsShResult {
	if len(results) == 0 {
		return nil
	}
	id = strings.TrimSpace(id)
	skillID = strings.TrimSpace(skillID)
	name = strings.TrimSpace(name)
	repo = strings.TrimSpace(repo)
	for i := range results {
		r := &results[i]
		if id != "" && r.ID == id {
			return r
		}
		if skillID != "" && r.SkillID == skillID {
			if repo == "" || r.Source == repo {
				return r
			}
		}
		if name != "" && strings.EqualFold(r.Name, name) {
			if repo == "" || r.Source == repo {
				return r
			}
		}
	}
	query := firstNonEmptyString(skillID, name, id)
	return skills.PickSkillsShExact(results, query)
}

func firstNonEmptyString(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
