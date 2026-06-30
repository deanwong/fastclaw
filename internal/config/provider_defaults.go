package config

import "strings"

const (
	DefaultMaaSProviderKey   = "TalentsView"
	DefaultMaaSProviderLabel = "泰为 MaaS"
)

func MaaSProviderKey() string {
	if key := strings.TrimSpace(LoadEnv().LLM.MaaSProviderKey); key != "" {
		return key
	}
	return DefaultMaaSProviderKey
}

func MaaSProviderLabel() string {
	if label := strings.TrimSpace(LoadEnv().LLM.MaaSProviderLabel); label != "" {
		return label
	}
	return DefaultMaaSProviderLabel
}

func IsMaaSProvider(name string) bool {
	return strings.EqualFold(strings.TrimSpace(name), MaaSProviderKey())
}

func ProviderWorkcodeHeader(name string) string {
	if IsMaaSProvider(name) {
		return "USERID"
	}
	return ""
}

// ProviderDefaults returns built-in defaults for known provider keys.
// The company MaaS transport settings are deployment-owned; users still
// provide their own API key and model ids.
func ProviderDefaults(name string) ProviderConfig {
	if IsMaaSProvider(name) {
		return ProviderConfig{
			APIBase:  LoadEnv().LLM.MaaSAPIBase,
			APIType:  "openai-chat",
			AuthType: "bearer-token",
		}
	}
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "anthropic":
		return ProviderConfig{APIBase: "https://api.anthropic.com", APIType: "anthropic-messages", AuthType: "api-key"}
	case "openrouter":
		return ProviderConfig{APIBase: "https://openrouter.ai/api/v1", APIType: "openai-chat", AuthType: "bearer-token"}
	case "ollama":
		return ProviderConfig{APIBase: "http://localhost:11434/v1", APIType: "openai-chat", AuthType: "bearer-token"}
	case "groq":
		return ProviderConfig{APIBase: "https://api.groq.com/openai/v1", APIType: "openai-chat", AuthType: "bearer-token"}
	case "deepseek":
		return ProviderConfig{APIBase: "https://api.deepseek.com", APIType: "openai-chat", AuthType: "bearer-token"}
	case "mistral":
		return ProviderConfig{APIBase: "https://api.mistral.ai/v1", APIType: "openai-chat", AuthType: "bearer-token"}
	case "openai":
		return ProviderConfig{APIBase: "https://api.openai.com/v1", APIType: "openai-chat", AuthType: "bearer-token"}
	default:
		return ProviderConfig{}
	}
}

// ApplyProviderDefaults fills unset transport fields from built-in presets.
// It intentionally does not touch APIKey or Models, which are user-owned.
func ApplyProviderDefaults(name string, pc ProviderConfig) ProviderConfig {
	defaults := ProviderDefaults(name)
	if IsMaaSProvider(name) && defaults.APIBase != "" {
		pc.APIBase = defaults.APIBase
	}
	if pc.APIBase == "" {
		pc.APIBase = defaults.APIBase
	}
	if pc.APIType == "" {
		pc.APIType = defaults.APIType
	}
	if pc.AuthType == "" {
		pc.AuthType = defaults.AuthType
	}
	return pc
}
