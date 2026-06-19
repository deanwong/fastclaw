package skills

import (
	"strings"

	"github.com/fastclaw-ai/fastclaw/internal/config"
)

const (
	RegistrySkillHub = "skillhub"
	RegistryInternet = "internet"
)

// RegistryMode returns the configured skill registry backend. The company
// SkillHub remains the default; internet restores the public skills.sh/ClawHub
// path used before the SkillHub integration.
func RegistryMode() string {
	mode := strings.TrimSpace(strings.ToLower(config.LoadEnv().LLM.SkillRegistry))
	switch mode {
	case "", RegistrySkillHub:
		return RegistrySkillHub
	case RegistryInternet:
		return RegistryInternet
	default:
		return RegistrySkillHub
	}
}

func UseSkillHubRegistry() bool {
	return RegistryMode() == RegistrySkillHub
}
