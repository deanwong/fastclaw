package config

import (
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"unicode"
)

const (
	DefaultMaaSVendorID    = "TalentsView"
	DefaultMaaSVendorLabel = "泰为 MaaS"

	VendorTalentsView = "TalentsView"
	VendorOpenAI      = "OpenAI"
	VendorOpenRouter  = "OpenRouter"
	VendorAnthropic   = "Anthropic"
	VendorDeepSeek    = "DeepSeek"
	VendorOllama      = "Ollama"
	VendorMistral     = "Mistral"
	VendorGroq        = "Groq"
	VendorCustom      = "Custom"
)

type ProviderVendor struct {
	ID              string
	DisplayName     string
	DefaultAPIBase  string
	DefaultAPIType  string
	DefaultAuthType string
	BuiltInAPIBase  bool
	LockedTransport bool
	WorkcodeHeader  string
}

func MaaSVendorID() string {
	if id := strings.TrimSpace(LoadEnv().LLM.MaaSVendorID); id != "" {
		return id
	}
	return DefaultMaaSVendorID
}

func MaaSVendorLabel() string {
	if label := strings.TrimSpace(LoadEnv().LLM.MaaSVendorLabel); label != "" {
		return label
	}
	return DefaultMaaSVendorLabel
}

func ProviderVendors() map[string]ProviderVendor {
	env := LoadEnv()
	maasVendorID := MaaSVendorID()
	maasAPIType := strings.TrimSpace(env.LLM.MaaSAPIType)
	if maasAPIType == "" {
		maasAPIType = "openai-chat"
	}
	return map[string]ProviderVendor{
		maasVendorID: {
			ID:              maasVendorID,
			DisplayName:     MaaSVendorLabel(),
			DefaultAPIBase:  env.LLM.MaaSAPIBase,
			DefaultAPIType:  maasAPIType,
			DefaultAuthType: "bearer-token",
			BuiltInAPIBase:  true,
			LockedTransport: true,
			WorkcodeHeader:  "USERID",
		},
		VendorOpenAI: {
			ID:              VendorOpenAI,
			DisplayName:     "OpenAI",
			DefaultAPIBase:  "https://api.openai.com/v1",
			DefaultAPIType:  "openai-chat",
			DefaultAuthType: "bearer-token",
		},
		VendorOpenRouter: {
			ID:              VendorOpenRouter,
			DisplayName:     "OpenRouter",
			DefaultAPIBase:  "https://openrouter.ai/api/v1",
			DefaultAPIType:  "openai-chat",
			DefaultAuthType: "bearer-token",
		},
		VendorAnthropic: {
			ID:              VendorAnthropic,
			DisplayName:     "Anthropic",
			DefaultAPIBase:  "https://api.anthropic.com",
			DefaultAPIType:  "anthropic-messages",
			DefaultAuthType: "api-key",
		},
		VendorDeepSeek: {
			ID:              VendorDeepSeek,
			DisplayName:     "DeepSeek",
			DefaultAPIBase:  "https://api.deepseek.com",
			DefaultAPIType:  "openai-chat",
			DefaultAuthType: "bearer-token",
		},
		VendorOllama: {
			ID:              VendorOllama,
			DisplayName:     "Ollama",
			DefaultAPIBase:  "http://localhost:11434/v1",
			DefaultAPIType:  "openai-chat",
			DefaultAuthType: "bearer-token",
		},
		VendorMistral: {
			ID:              VendorMistral,
			DisplayName:     "Mistral",
			DefaultAPIBase:  "https://api.mistral.ai/v1",
			DefaultAPIType:  "openai-chat",
			DefaultAuthType: "bearer-token",
		},
		VendorGroq: {
			ID:              VendorGroq,
			DisplayName:     "Groq",
			DefaultAPIBase:  "https://api.groq.com/openai/v1",
			DefaultAPIType:  "openai-chat",
			DefaultAuthType: "bearer-token",
		},
		VendorCustom: {
			ID:              VendorCustom,
			DisplayName:     "Custom",
			DefaultAPIType:  "openai-chat",
			DefaultAuthType: "bearer-token",
		},
	}
}

func ProviderVendorByID(id string) (ProviderVendor, bool) {
	id = strings.TrimSpace(id)
	for _, v := range ProviderVendors() {
		if strings.EqualFold(v.ID, id) {
			return v, true
		}
	}
	if strings.EqualFold(id, VendorTalentsView) {
		if v, ok := ProviderVendors()[MaaSVendorID()]; ok {
			return v, true
		}
	}
	return ProviderVendor{}, false
}

func InferProviderVendorID(oldName string) string {
	n := strings.TrimSpace(oldName)
	switch strings.ToLower(n) {
	case strings.ToLower(MaaSVendorID()), strings.ToLower(DefaultMaaSVendorID), "maas":
		return MaaSVendorID()
	case "openai":
		return VendorOpenAI
	case "openrouter":
		return VendorOpenRouter
	case "anthropic":
		return VendorAnthropic
	case "deepseek":
		return VendorDeepSeek
	case "ollama":
		return VendorOllama
	case "mistral":
		return VendorMistral
	case "groq":
		return VendorGroq
	default:
		return VendorCustom
	}
}

func ProviderVendorAllowlist() map[string]bool {
	raw := strings.TrimSpace(LoadEnv().LLM.ProviderVendors)
	if raw == "" {
		return nil
	}
	out := map[string]bool{}
	for _, part := range strings.Split(raw, ",") {
		id := strings.TrimSpace(part)
		if id == "" {
			continue
		}
		if v, ok := ProviderVendorByID(id); ok {
			out[v.ID] = true
			continue
		}
		out[id] = true
	}
	return out
}

func ProviderVendorAllowed(vendorID string) bool {
	allowed := ProviderVendorAllowlist()
	if len(allowed) == 0 {
		return true
	}
	v, ok := ProviderVendorByID(vendorID)
	if !ok {
		return false
	}
	return allowed[v.ID]
}

func ProviderDefaults(pc ProviderConfig) ProviderConfig {
	v, ok := ProviderVendorByID(pc.VendorID)
	if !ok {
		return ProviderConfig{}
	}
	return ProviderConfig{
		VendorID: v.ID,
		APIBase:  v.DefaultAPIBase,
		APIType:  v.DefaultAPIType,
		AuthType: v.DefaultAuthType,
	}
}

// ApplyProviderDefaults fills transport fields from the provider's vendor
// defaults. It intentionally does not touch APIKey or Models, which are
// user-owned. Built-in API bases and locked transports are deployment-owned.
func ApplyProviderDefaults(_ string, pc ProviderConfig) ProviderConfig {
	defaults := ProviderDefaults(pc)
	if defaults.VendorID != "" {
		pc.VendorID = defaults.VendorID
	}
	if v, ok := ProviderVendorByID(pc.VendorID); ok {
		if v.BuiltInAPIBase && defaults.APIBase != "" {
			pc.APIBase = defaults.APIBase
		}
		if v.LockedTransport {
			if defaults.APIType != "" {
				pc.APIType = defaults.APIType
			}
			if defaults.AuthType != "" {
				pc.AuthType = defaults.AuthType
			}
		}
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

// talentsViewErrorEnvelope is the built-in error-envelope config for MaaS-style
// providers that return JSON errors with HTTP 200.
var talentsViewErrorEnvelope = &ErrorEnvelopeConfig{
	Enabled:   true,
	CodeField: "code",
	MsgField:  "msg",
	Handlers: map[int]string{
		809: "当前 API key 没有可用资源，请检查 key 配置",
		400: "{{.error.message}}",
	},
}

// ErrorEnvelopeForVendor returns the built-in error-envelope config for a given
// vendor. It is assembled in code and never persisted. Add new vendor-specific
// envelopes to the map below.
func ErrorEnvelopeForVendor(vendorID string) *ErrorEnvelopeConfig {
	defaults := map[string]*ErrorEnvelopeConfig{
		VendorTalentsView: talentsViewErrorEnvelope,
	}
	// Environment may override the built-in MaaS vendor ID.
	if maasID := MaaSVendorID(); maasID != VendorTalentsView {
		defaults[maasID] = talentsViewErrorEnvelope
	}
	return defaults[vendorID]
}

func ProviderWorkcodeHeader(pc ProviderConfig) string {
	if v, ok := ProviderVendorByID(pc.VendorID); ok {
		return v.WorkcodeHeader
	}
	return ""
}

func ValidateProviderConfig(profileID string, pc ProviderConfig) error {
	if strings.TrimSpace(pc.VendorID) == "" {
		return errors.New("provider config is missing vendorId; run provider profile migration")
	}
	if strings.TrimSpace(pc.ProfileID) == "" {
		return errors.New("provider config is missing profileId; run provider profile migration")
	}
	if pc.ProfileID != profileID {
		return fmt.Errorf("provider config profileId %q does not match configs.name %q", pc.ProfileID, profileID)
	}
	if strings.TrimSpace(pc.DisplayName) == "" {
		return errors.New("provider config is missing displayName; run provider profile migration")
	}
	if _, ok := ProviderVendorByID(pc.VendorID); !ok {
		return fmt.Errorf("unknown provider vendorId %q", pc.VendorID)
	}
	return nil
}

func SlugVendorID(vendorID string) string {
	return slugKey(vendorID)
}

func LegacyProfileID(vendorID, oldName string) string {
	return SlugVendorID(vendorID) + "_legacy_" + slugKey(oldName)
}

func GenerateProfileID(vendorID string, exists func(string) bool) (string, error) {
	prefix := SlugVendorID(vendorID)
	if prefix == "" {
		prefix = "custom"
	}
	for i := 0; i < 20; i++ {
		suffix, err := randomBase36(7)
		if err != nil {
			return "", err
		}
		id := prefix + "_" + suffix
		if exists == nil || !exists(id) {
			return id, nil
		}
	}
	return "", errors.New("generate provider profile id: too many collisions")
}

func slugKey(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	var b strings.Builder
	lastUnderscore := false
	for _, r := range value {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
			lastUnderscore = false
			continue
		}
		if unicode.IsSpace(r) || r == '-' || r == '_' {
			if b.Len() > 0 && !lastUnderscore {
				b.WriteByte('_')
				lastUnderscore = true
			}
		}
	}
	return strings.Trim(b.String(), "_")
}

func randomBase36(n int) (string, error) {
	const alphabet = "0123456789abcdefghijklmnopqrstuvwxyz"
	var b strings.Builder
	max := big.NewInt(int64(len(alphabet)))
	for i := 0; i < n; i++ {
		x, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		b.WriteByte(alphabet[x.Int64()])
	}
	return b.String(), nil
}
