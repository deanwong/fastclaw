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
	// Only serialize messages when payload capture is enabled — avoids
	// repeated JSON marshalling on every LLM call when tracing is on but
	// capture is off.
	var inputJSON string
	if p.cfg.Capture.Input {
		inputJSON = RedactText(serializeMessages(messages), p.cfg.Redaction)
	}
	attrs := map[string]any{
		AttrLangfuseObsType:   "GENERATION",
		AttrLangfuseObsModel:  model,
		AttrGenAISystem:       p.agent.ProviderKey,
		AttrGenAIRequestModel: model,
		AttrFCAgentID:         p.agent.AgentID,
		AttrFCStreaming:       false,
	}
	if inputJSON != "" {
		attrs[AttrLangfuseObsInput] = inputJSON
		attrs["gen_ai.prompt"] = inputJSON
	}
	ctx, span := p.tracer.StartChild(ctx, SpanLLMGeneration, attrs)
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
	var inputJSON string
	if p.cfg.Capture.Input {
		inputJSON = RedactText(serializeMessages(messages), p.cfg.Redaction)
	}
	attrs := map[string]any{
		AttrLangfuseObsType:   "GENERATION",
		AttrLangfuseObsModel:  model,
		AttrGenAISystem:       p.agent.ProviderKey,
		AttrGenAIRequestModel: model,
		AttrFCAgentID:         p.agent.AgentID,
		AttrFCStreaming:       true,
	}
	if inputJSON != "" {
		attrs[AttrLangfuseObsInput] = inputJSON
		attrs["gen_ai.prompt"] = inputJSON
	}
	ctx, spanHandle := p.tracer.StartChild(ctx, SpanLLMGeneration, attrs)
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
	attrs := map[string]any{
		AttrFCStreaming:       streaming,
		AttrFCThinkingPresent: resp.Thinking != "",
		AttrFCToolsRequested:  len(resp.ToolCalls),
	}
	// Gate payload capture on config — avoids unnecessary serialisation and
	// keeps PII out of Langfuse when the operator hasn't explicitly opted in.
	if p.cfg.Capture.Output {
		outputJSON := ""
		if resp.Content != "" {
			outputJSON = truncateString(RedactText(resp.Content, p.cfg.Redaction), maxGenOutputRunes)
		} else if len(resp.ToolCalls) > 0 {
			// For tool-call-only responses, show the tool calls as output.
			if raw, err := json.Marshal(resp.ToolCalls); err == nil {
				outputJSON = truncateString(RedactJSON(string(raw), p.cfg.Redaction), maxGenOutputRunes)
			}
		}
		if outputJSON != "" {
			attrs[AttrLangfuseObsOutput] = outputJSON
			attrs["gen_ai.completion"] = outputJSON
		}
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
