package tools

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/fastclaw-ai/fastclaw/internal/skills"
)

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
