package provider

import "strings"

// NewOpenAIWithAPIType creates a new OpenAI-compatible provider with
// deployment-specific path normalization, such as openai-chat-root for
// gateways that expose /chat/completions at the configured base.
func NewOpenAIWithAPIType(apiKey, apiBase, apiType string, opts ...OpenAIOption) *OpenAIProvider {
	if strings.TrimSpace(apiType) == "" {
		apiType = "openai-chat"
	}
	p := &OpenAIProvider{
		apiKey:  apiKey,
		apiBase: NormalizeAPIBase(apiBase, apiType),
		client:  newLLMHTTPClient(),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(p)
		}
	}
	return p
}
