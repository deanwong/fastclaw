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
	installSkillAuto       = skills.InstallAuto
	installSkillFromGitHub = skills.InstallFromGitHubRepo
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
	r.Register(
		"search_skills",
		"Search for skills on skills.sh (primary registry) and clawhub.ai. Returns the top matches so you can pick one to install.",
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
				for _, r := range sh[:limit] {
					fmt.Fprintf(&b, "- %s (from %s, %d installs)\n", r.SkillID, r.Source, r.Installs)
				}
			} else if shErr != nil {
				fmt.Fprintf(&b, "skills.sh search error: %v\n", shErr)
			} else {
				b.WriteString("skills.sh: no matches\n")
			}
			return b.String(), nil
		},
	)

	r.Register(
		"install_skill",
		"Install a skill. Use scope=\"user\" by default for skills requested during chat; it installs into the current user's personal skill bucket and follows them across agents. Use scope=\"agent\" only when the user explicitly asks to modify this agent's shared capabilities and the caller owns/admins this agent. Tries skills.sh first, then clawhub.ai. If neither has it, returns a not-found error — at that point ask the user whether to build a custom skill with the skill-creator skill instead of retrying.",
		map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"name": map[string]interface{}{
					"type":        "string",
					"description": "Skill name/slug (what you'd see listed on skills.sh or clawhub). For GitHub installs, use 'owner/repo' in the `repo` field instead.",
				},
				"repo": map[string]interface{}{
					"type":        "string",
					"description": "Optional: GitHub 'owner/repo' to install from a specific repo instead of the public registries. When set, `name` is the skill folder inside the repo (omit for whole-repo skills).",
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
				Name  string `json:"name"`
				Repo  string `json:"repo"`
				Scope string `json:"scope"`
			}
			if err := json.Unmarshal(args, &params); err != nil {
				return "", err
			}
			if params.Name == "" && params.Repo == "" {
				return "", fmt.Errorf("name or repo is required")
			}
			target, err := r.skillInstallTarget(ctx, params.Scope, agentSkillsDir)
			if err != nil {
				return "", err
			}

			var (
				result *skills.Result
			)
			switch {
			case params.Repo != "":
				result, err = installSkillFromGitHub(params.Repo, params.Name, target.dir)
			default:
				result, err = installSkillAuto(params.Name, target.dir)
			}
			if err != nil {
				return "", fmt.Errorf("%w — if the user still wants this capability, offer to build a custom skill using the skill-creator skill", err)
			}
			if target.owner != "" && r.workspaceStore != nil {
				if err := skills.SyncSkillUp(ctx, r.workspaceStore, target.owner, result.Name, target.dir); err != nil {
					return "", fmt.Errorf("mirror installed skill to workspace store: %w", err)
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
