package observability

import (
	"context"
	"encoding/json"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/provider"
)

// maxGenInputRunes is the max character limit for generation input sent to Langfuse.
// LLM prompts can be very large; we keep the most recent messages and trim older ones.
const maxGenInputRunes = 8000

// maxGenOutputRunes is the max character limit for generation output.
const maxGenOutputRunes = 4000

// ProviderAgentMeta carries per-agent metadata stamped onto generation spans.
type ProviderAgentMeta struct {
	AgentID     string
	AgentName   string
	Model       string
	ProviderKey string
}

// ObservedProvider wraps a provider.Provider to create llm.generation spans
// around every Chat and ChatStream call. It is the single instrumentation
// point for LLM usage — no call site needs its own timing or token code.
type ObservedProvider struct {
	next   provider.Provider
	tracer RuntimeTracer
	agent  ProviderAgentMeta
	cfg    Config
}

// WrapProvider wraps next with observability. Returns next unchanged when
// tracer is nil or disabled, so the hot path is zero-cost.
func WrapProvider(next provider.Provider, tracer RuntimeTracer, agent ProviderAgentMeta, cfg Config) provider.Provider {
	if next == nil {
		return next
	}
	if tracer == nil || !tracer.Enabled() {
		return next
	}
	return &ObservedProvider{next: next, tracer: tracer, agent: agent, cfg: cfg}
}

// Chat implements provider.Provider.
func (p *ObservedProvider) Chat(ctx context.Context, messages []provider.Message, tools []provider.Tool, model string, maxTokens int, temperature float64) (*provider.Response, error) {
	inputJSON := serializeMessages(messages)
	ctx, span := p.tracer.StartChild(ctx, SpanLLMGeneration, map[string]any{
		// Langfuse observation type — marks this as a generation.
		AttrLangfuseObsType:   "GENERATION",
		AttrLangfuseObsModel:  model,
		AttrGenAISystem:       p.agent.ProviderKey,
		AttrGenAIRequestModel: model,
		AttrFCAgentID:         p.agent.AgentID,
		AttrFCStreaming:       false,
		// Set input immediately so it's visible even if the call fails.
		AttrLangfuseObsInput: inputJSON,
		"gen_ai.prompt":      inputJSON,
	})
	start := time.Now()
	resp, err := p.next.Chat(ctx, messages, tools, model, maxTokens, temperature)
	_ = start
	if err != nil {
		span.End(err)
		return resp, err
	}
	if resp != nil {
		span.SetAttrs(p.buildGenAttrs(resp, false))
	}
	span.End(nil)
	return resp, nil
}

// ChatStream implements provider.Provider.
func (p *ObservedProvider) ChatStream(ctx context.Context, messages []provider.Message, tools []provider.Tool, model string, maxTokens int, temperature float64) (*provider.StreamReader, error) {
	inputJSON := serializeMessages(messages)
	ctx, spanHandle := p.tracer.StartChild(ctx, SpanLLMGeneration, map[string]any{
		AttrLangfuseObsType:   "GENERATION",
		AttrLangfuseObsModel:  model,
		AttrGenAISystem:       p.agent.ProviderKey,
		AttrGenAIRequestModel: model,
		AttrFCAgentID:         p.agent.AgentID,
		AttrFCStreaming:       true,
		AttrLangfuseObsInput:  inputJSON,
		"gen_ai.prompt":       inputJSON,
	})
	sr, err := p.next.ChatStream(ctx, messages, tools, model, maxTokens, temperature)
	if err != nil {
		spanHandle.End(err)
		return sr, err
	}
	// Wrap the reader so we can close the span on completion.
	return provider.WrapStreamReaderWithHook(sr, func(final *provider.StreamChunk, readErr error) {
		if final != nil {
			spanHandle.SetAttrs(p.buildStreamAttrs(final))
		}
		spanHandle.End(readErr)
	}), nil
}

func (p *ObservedProvider) buildGenAttrs(resp *provider.Response, streaming bool) map[string]any {
	outputJSON := ""
	if resp.Content != "" {
		outputJSON = truncateString(resp.Content, maxGenOutputRunes)
	} else if len(resp.ToolCalls) > 0 {
		// For tool-call-only responses, show the tool calls as output.
		if raw, err := json.Marshal(resp.ToolCalls); err == nil {
			outputJSON = string(raw)
		}
	}
	attrs := map[string]any{
		AttrFCStreaming:       streaming,
		AttrFCThinkingPresent: resp.Thinking != "",
		AttrFCToolsRequested:  len(resp.ToolCalls),
	}
	if outputJSON != "" {
		attrs[AttrLangfuseObsOutput] = outputJSON
		attrs["gen_ai.completion"] = outputJSON
	}
	if resp.Usage.InputTokens > 0 {
		attrs[AttrLangfuseInputTokens] = resp.Usage.InputTokens
	}
	if resp.Usage.OutputTokens > 0 {
		attrs[AttrLangfuseOutputTokens] = resp.Usage.OutputTokens
	}
	if resp.Usage.CacheReadTokens > 0 {
		attrs[AttrFCCacheReadTokens] = resp.Usage.CacheReadTokens
	}
	if resp.Usage.CacheCreationTokens > 0 {
		attrs[AttrFCCacheWriteTokens] = resp.Usage.CacheCreationTokens
	}
	return attrs
}

func (p *ObservedProvider) buildStreamAttrs(chunk *provider.StreamChunk) map[string]any {
	return p.buildGenAttrs(&provider.Response{
		Content:   chunk.Content,
		ToolCalls: chunk.ToolCalls,
		Thinking:  chunk.Thinking,
		Usage:     chunk.Usage,
	}, true)
}

// serializeMessages converts the provider.Message slice to a compact JSON string
// suitable for langfuse.observation.input. We keep only essential fields and
// truncate long content to stay within Langfuse's payload limits.
func serializeMessages(messages []provider.Message) string {
	type msgSlim struct {
		Role    string `json:"role"`
		Content string `json:"content,omitempty"`
	}
	slim := make([]msgSlim, 0, len(messages))
	for _, m := range messages {
		content := m.Content
		if content == "" {
			content = m.TextContent()
		}
		content = truncateString(content, 500)
		slim = append(slim, msgSlim{Role: m.Role, Content: content})
	}
	raw, err := json.Marshal(slim)
	if err != nil {
		return "[]"
	}
	return truncateString(string(raw), maxGenInputRunes)
}

// truncateString limits s to maxRunes Unicode code points.
func truncateString(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes]) + "…"
}

// ensure ObservedProvider satisfies provider.Provider at compile time.
var _ provider.Provider = (*ObservedProvider)(nil)
