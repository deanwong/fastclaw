package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/fastclaw-ai/fastclaw/internal/logx"
	"github.com/fastclaw-ai/fastclaw/internal/skills"
)

var (
	searchSkillHub      = skills.SearchSkillHub
	installFromSkillHub = skills.InstallFromSkillHub
	installSkillAuto    = skills.InstallAuto
	installFromGitHub   = skills.InstallFromGitHubRepo
	installFromSkillsSh = skills.InstallFromSkillsSh
)

// RegisterSkillInstall wires the per-agent skill search and install tools
// into registry r.
//
// agentSkillsDir is the per-agent skills directory (conventionally
// <agentHome>/skills). The install tool also supports scope="user" when the
// registry has a per-user skills root configured; that is the default for
// chat-time installs so local, Docker, and remote sandbox modes all converge
// on the same durable user bucket.
//
// onReload is called after a successful install so the owning agent can
// re-scan its skills dir and expose the new skill on the next turn without
// a restart. Pass nil to disable hot reload.
func RegisterSkillInstall(r *Registry, agentSkillsDir string, onReload func()) {
	RegisterSkillInstallWithWorkcodeResolver(r, agentSkillsDir, onReload, nil)
}

func RegisterSkillInstallWithWorkcodeResolver(r *Registry, agentSkillsDir string, onReload func(), resolveWorkcode WorkcodeResolver) {
	if !skills.UseSkillHubRegistry() {
		registerLegacySkillInstall(r, agentSkillsDir, onReload)
		return
	}
	r.Register(
		"search_skills",
		"Search for skills in the company SkillHub. Returns the top matches so you can pick one to install.",
		map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"query": map[string]interface{}{
					"type":        "string",
					"description": "Search query (e.g. 'pdf', 'translation', 'web scraping')",
				},
			},
			"required": []string{"query"},
		},
		func(ctx context.Context, args json.RawMessage) (string, error) {
			var params struct {
				Query string `json:"query"`
			}
			if err := json.Unmarshal(args, &params); err != nil {
				return "", err
			}
			if params.Query == "" {
				return "", fmt.Errorf("query is required")
			}
			workcode, err := resolveSkillHubWorkcode(ctx, r, resolveWorkcode)
			if err != nil {
				return "", err
			}

			var b strings.Builder
			results, searchErr := searchSkillHub(ctx, params.Query, workcode)
			if searchErr == nil && len(results) > 0 {
				fmt.Fprintf(&b, "SkillHub (%d results):\n", len(results))
				limit := 10
				if len(results) < limit {
					limit = len(results)
				}
				for _, result := range results[:limit] {
					if result.Version != "" {
						fmt.Fprintf(&b, "- %s (%s, %d downloads; local dir %s)\n", result.ID, result.Version, result.Installs, result.SkillID)
					} else {
						fmt.Fprintf(&b, "- %s (%d downloads; local dir %s)\n", result.ID, result.Installs, result.SkillID)
					}
				}
			} else if searchErr != nil {
				fmt.Fprintf(&b, "SkillHub search error: %v\n", searchErr)
			} else {
				b.WriteString("SkillHub: no matches\n")
			}
			return b.String(), nil
		},
	)

	r.Register(
		"install_skill",
		"Install a skill from the company SkillHub. Use scope=\"user\" by default for skills requested during chat; it installs into the current user's personal skill bucket and follows them across agents. Use scope=\"agent\" only when the user explicitly asks to modify this agent's shared capabilities and the caller owns/admins this agent.",
		map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"name": map[string]interface{}{
					"type":        "string",
					"description": "SkillHub skill name/slug.",
				},
				"version": map[string]interface{}{
					"type":        "string",
					"description": "Optional SkillHub version. Omit to install the latest version.",
				},
				"scope": map[string]interface{}{
					"type":        "string",
					"enum":        []string{"user", "agent"},
					"description": "Where to install the skill. Default is `user` when a user skill bucket is available; use `agent` only for shared agent capabilities and only when the caller owns/admins the agent.",
				},
			},
			"required": []string{"name"},
		},
		func(ctx context.Context, args json.RawMessage) (string, error) {
			var params struct {
				Name    string `json:"name"`
				Version string `json:"version"`
				Scope   string `json:"scope"`
			}
			if err := json.Unmarshal(args, &params); err != nil {
				return "", err
			}
			if params.Name == "" {
				return "", fmt.Errorf("name is required")
			}
			target, err := r.skillInstallTarget(ctx, params.Scope, agentSkillsDir)
			if err != nil {
				return "", err
			}
			workcode, err := resolveSkillHubWorkcode(ctx, r, resolveWorkcode)
			if err != nil {
				return "", err
			}

			result, err := installFromSkillHub(ctx, params.Name, params.Version, workcode, target.dir)
			if err != nil {
				return "", err
			}
			if target.owner != "" && r.workspaceStore != nil {
				if _, err := skills.PublishSkillBundle(ctx, r.workspaceStore, target.owner, result.Name, target.dir, skills.BundleSource{Type: "skillhub", Version: result.Version}); err != nil {
					return "", fmt.Errorf("publish installed skill bundle: %w", err)
				}
			}

			if onReload != nil {
				onReload()
			}
			msg := fmt.Sprintf("Installed %q from %s to %s (%d files). Scope: %s.", result.Name, result.Source, result.InstalledAt, result.FilesWritten, target.scope)
			if result.Version != "" {
				msg += fmt.Sprintf(" Version/ref: %s.", result.Version)
			}
			if target.scope == "user" {
				msg += " The skill is available to this user across agents and will be picked up on the next turn."
			} else {
				msg += " The skill is now available in this agent only; it will be picked up on the next turn."
			}
			return msg, nil
		},
	)

	r.Register(
		"publish_skill",
		"Publish unpublished changes for a skill draft. Use this after editing files under skills/<name>/... when the user wants the modified skill to become active.",
		map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"name": map[string]interface{}{
					"type":        "string",
					"description": "Skill folder name under skills/.",
				},
				"scope": map[string]interface{}{
					"type":        "string",
					"enum":        []string{"user", "agent"},
					"description": "Where to publish the skill. Default is `user` when a user skill bucket is available.",
				},
			},
			"required": []string{"name"},
		},
		func(ctx context.Context, args json.RawMessage) (string, error) {
			var params struct {
				Name  string `json:"name"`
				Scope string `json:"scope"`
			}
			if err := json.Unmarshal(args, &params); err != nil {
				return "", err
			}
			params.Name = strings.TrimSpace(params.Name)
			if params.Name == "" {
				return "", fmt.Errorf("name is required")
			}
			if strings.ContainsAny(params.Name, `/\`) || params.Name == "." || params.Name == ".." {
				return "", fmt.Errorf("invalid skill name %q", params.Name)
			}
			target, err := r.skillInstallTarget(ctx, params.Scope, agentSkillsDir)
			if err != nil {
				return "", err
			}
			manifest, err := skills.PublishSkillDraft(ctx, r.workspaceStore, target.owner, params.Name, target.dir, skills.BundleSource{Type: "publish"})
			if err != nil {
				return "", fmt.Errorf("publish skill draft: %w", err)
			}
			if onReload != nil {
				onReload()
			}
			return fmt.Sprintf("Published skill %q to %s scope (%d files, %d bytes bundle).", params.Name, target.scope, manifest.FileCount, manifest.BundleBytes), nil
		},
	)
}

func registerLegacySkillInstall(r *Registry, agentSkillsDir string, onReload func()) {
	r.Register(
		"search_skills",
		"Search for skills on skills.sh. Returns the top matches so you can pick one to install. ClawHub installs are supported only when you already know the slug; they do not appear in these search results.",
		map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"query": map[string]interface{}{
					"type":        "string",
					"description": "Search query (e.g. 'pdf', 'translation', 'web scraping')",
				},
			},
			"required": []string{"query"},
		},
		func(ctx context.Context, args json.RawMessage) (string, error) {
			var params struct {
				Query string `json:"query"`
			}
			if err := json.Unmarshal(args, &params); err != nil {
				return "", err
			}
			if params.Query == "" {
				return "", fmt.Errorf("query is required")
			}

			var b strings.Builder
			sh, shErr := skills.SearchSkillsSh(params.Query)
			if shErr == nil && len(sh) > 0 {
				fmt.Fprintf(&b, "skills.sh (%d results):\n", len(sh))
				limit := 10
				if len(sh) < limit {
					limit = len(sh)
				}
				for _, result := range sh[:limit] {
					fmt.Fprintf(&b, "- %s (from %s, %d installs)\n", result.SkillID, result.Source, result.Installs)
				}
			} else if shErr != nil {
				logx.Warn(ctx, "skills.sh search failed",
					"query", params.Query, "error", shErr)
				fmt.Fprintf(&b, "skills.sh search error: %v\n", shErr)
			} else {
				b.WriteString("skills.sh: no matches\n")
			}
			return b.String(), nil
		},
	)

	r.Register(
		"install_skill",
		"Install a skill. Use scope=\"user\" by default for skills requested during chat; it installs into the current user's personal skill bucket and follows them across agents. Use scope=\"agent\" only when the user explicitly asks to modify this agent's shared capabilities and the caller owns/admins this agent. Auto install tries skills.sh first, then clawhub.ai. search_skills only returns skills.sh results, so ClawHub installs require a known slug. When installing a result returned by search_skills, pass its skill name plus repo/source to avoid duplicate-name ambiguity. If neither registry has it, returns a not-found error — at that point ask the user whether to build a custom skill with the skill-creator skill instead of retrying.",
		map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"name": map[string]interface{}{
					"type":        "string",
					"description": "Skill name or slug. For skills.sh search results, pass the listed skill name or skillId. For ClawHub installs, pass the known ClawHub slug.",
				},
				"skillId": map[string]interface{}{
					"type":        "string",
					"description": "Optional exact skills.sh skillId. Use this when it differs from the display name.",
				},
				"repo": map[string]interface{}{
					"type":        "string",
					"description": "Optional exact source from search_skills, usually GitHub 'owner/repo'. With name/skillId it installs that specific skills.sh result; with source=\"github\" it installs from the GitHub repo directly.",
				},
				"source": map[string]interface{}{
					"type":        "string",
					"enum":        []string{"auto", "skills.sh", "skillssh", "github"},
					"description": "Optional install source. Use source=\"github\" only for direct GitHub repo installs; omit it or use skills.sh for search result installs.",
				},
				"scope": map[string]interface{}{
					"type":        "string",
					"enum":        []string{"user", "agent"},
					"description": "Where to install the skill. Default is `user` when a user skill bucket is available; use `agent` only for shared agent capabilities and only when the caller owns/admins the agent.",
				},
			},
			"required": []string{"name"},
		},
		func(ctx context.Context, args json.RawMessage) (string, error) {
			var params struct {
				Name    string `json:"name"`
				SkillID string `json:"skillId"`
				Repo    string `json:"repo"`
				Source  string `json:"source"`
				Scope   string `json:"scope"`
			}
			if err := json.Unmarshal(args, &params); err != nil {
				return "", err
			}
			if params.SkillID != "" {
				params.Name = params.SkillID
			}
			if params.Name == "" && params.Repo == "" {
				return "", fmt.Errorf("name or repo is required")
			}
			target, err := r.skillInstallTarget(ctx, params.Scope, agentSkillsDir)
			if err != nil {
				return "", err
			}

			var result *skills.Result
			source := strings.TrimSpace(strings.ToLower(params.Source))
			if source == "github" || (params.Repo != "" && params.Name == "") {
				result, err = installFromGitHub(params.Repo, params.Name, target.dir)
			} else if params.Repo != "" {
				result, err = installFromSkillsSh(skills.SkillsShResult{
					ID:      params.Repo + "/" + params.Name,
					SkillID: params.Name,
					Source:  params.Repo,
				}, target.dir)
			} else {
				result, err = installSkillAuto(params.Name, target.dir)
			}
			if err != nil {
				logx.Warn(ctx, "internet skill install failed",
					"name", params.Name, "skillId", params.SkillID,
					"repo", params.Repo, "source", source, "error", err)
				return "", fmt.Errorf("%w — if the user still wants this capability, offer to build a custom skill using the skill-creator skill", err)
			}
			if target.owner != "" && r.workspaceStore != nil {
				if _, err := skills.PublishSkillBundle(ctx, r.workspaceStore, target.owner, result.Name, target.dir, skills.BundleSource{Type: result.Source, Version: result.Version}); err != nil {
					return "", fmt.Errorf("publish installed skill bundle: %w", err)
				}
			}

			if onReload != nil {
				onReload()
			}
			msg := fmt.Sprintf("Installed %q from %s to %s (%d files). Scope: %s.", result.Name, result.Source, result.InstalledAt, result.FilesWritten, target.scope)
			if result.Version != "" {
				msg += fmt.Sprintf(" Version/ref: %s.", result.Version)
			}
			if target.scope == "user" {
				msg += " The skill is available to this user across agents and will be picked up on the next turn."
			} else {
				msg += " The skill is now available in this agent only; it will be picked up on the next turn."
			}
			return msg, nil
		},
	)

	registerPublishSkill(r, agentSkillsDir, onReload)
}

func registerPublishSkill(r *Registry, agentSkillsDir string, onReload func()) {
	r.Register(
		"publish_skill",
		"Publish unpublished changes for a skill draft. Use this after editing files under skills/<name>/... when the user wants the modified skill to become active.",
		map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"name": map[string]interface{}{
					"type":        "string",
					"description": "Skill folder name under skills/.",
				},
				"scope": map[string]interface{}{
					"type":        "string",
					"enum":        []string{"user", "agent"},
					"description": "Where to publish the skill. Default is `user` when a user skill bucket is available.",
				},
			},
			"required": []string{"name"},
		},
		func(ctx context.Context, args json.RawMessage) (string, error) {
			var params struct {
				Name  string `json:"name"`
				Scope string `json:"scope"`
			}
			if err := json.Unmarshal(args, &params); err != nil {
				return "", err
			}
			params.Name = strings.TrimSpace(params.Name)
			if params.Name == "" {
				return "", fmt.Errorf("name is required")
			}
			if strings.ContainsAny(params.Name, `/\`) || params.Name == "." || params.Name == ".." {
				return "", fmt.Errorf("invalid skill name %q", params.Name)
			}
			target, err := r.skillInstallTarget(ctx, params.Scope, agentSkillsDir)
			if err != nil {
				return "", err
			}
			manifest, err := skills.PublishSkillDraft(ctx, r.workspaceStore, target.owner, params.Name, target.dir, skills.BundleSource{Type: "publish"})
			if err != nil {
				return "", fmt.Errorf("publish skill draft: %w", err)
			}
			if onReload != nil {
				onReload()
			}
			return fmt.Sprintf("Published skill %q to %s scope (%d files, %d bytes bundle).", params.Name, target.scope, manifest.FileCount, manifest.BundleBytes), nil
		},
	)
}

func resolveSkillHubWorkcode(ctx context.Context, r *Registry, resolve WorkcodeResolver) (string, error) {
	workcode, err := resolveChatterWorkcode(ctx, r, resolve)
	if err != nil {
		if err.Error() == "enterprise workcode resolver not configured" {
			return "", fmt.Errorf("SkillHub workcode resolver not configured")
		}
		if err.Error() == "current FastClaw user id not available for enterprise workcode" {
			return "", fmt.Errorf("current FastClaw user id not available for SkillHub")
		}
		return "", err
	}
	if strings.TrimSpace(workcode) == "" {
		return "", fmt.Errorf("当前用户没有企业工号映射，无法访问 SkillHub")
	}
	return workcode, nil
}

type skillInstallTarget struct {
	scope string
	dir   string
	owner string
}

func (r *Registry) skillInstallTarget(ctx context.Context, requestedScope, agentSkillsDir string) (skillInstallTarget, error) {
	scope := strings.TrimSpace(strings.ToLower(requestedScope))
	if scope == "" {
		if r != nil && r.userSkillsRoot != "" && r.chatterUserIDFor(ctx) != "" {
			scope = "user"
		} else {
			scope = "agent"
		}
	}
	switch scope {
	case "user":
		if r == nil || r.userSkillsRoot == "" || r.chatterUserIDFor(ctx) == "" {
			return skillInstallTarget{}, fmt.Errorf("user skill directory not configured")
		}
		return skillInstallTarget{
			scope: "user",
			dir:   filepath.Join(r.userSkillsRoot, "skills"),
			owner: skills.UserSkillOwner(r.chatterUserIDFor(ctx)),
		}, nil
	case "agent":
		if r != nil && !r.callerIsAdminFor(ctx) {
			return skillInstallTarget{}, fmt.Errorf("agent-scope skill install requires agent owner/admin")
		}
		if agentSkillsDir == "" {
			return skillInstallTarget{}, fmt.Errorf("agent skills directory not configured")
		}
		owner := ""
		if r != nil {
			owner = r.agentID
		}
		return skillInstallTarget{scope: "agent", dir: agentSkillsDir, owner: owner}, nil
	default:
		return skillInstallTarget{}, fmt.Errorf("invalid skill install scope %q", requestedScope)
	}
}
