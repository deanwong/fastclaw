package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/fastclaw-ai/fastclaw/internal/skills"
)

var (
	searchSkillHub      = skills.SearchSkillHub
	installFromSkillHub = skills.InstallFromSkillHub
)

type WorkcodeResolver func(ctx context.Context, userID string) (string, error)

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

func resolveSkillHubWorkcode(ctx context.Context, r *Registry, resolve WorkcodeResolver) (string, error) {
	if resolve == nil {
		return "", fmt.Errorf("SkillHub workcode resolver not configured")
	}
	userID := ""
	if r != nil {
		userID = r.chatterUserIDFor(ctx)
	}
	if userID == "" {
		return "", fmt.Errorf("current FastClaw user id not available for SkillHub")
	}
	workcode, err := resolve(ctx, userID)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(workcode) == "" {
		return "", fmt.Errorf("当前用户没有企业工号映射，无法访问 SkillHub")
	}
	return strings.TrimSpace(workcode), nil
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
