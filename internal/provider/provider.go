package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/config"
)

// newLLMHTTPClient returns an *http.Client suitable for streaming LLM
// API calls.
//
// Why not the zero-value &http.Client{}: it has no client-level timeout
// (which we want — long SSE streams take minutes to drain) but also no
// ResponseHeaderTimeout, so if the upstream server stops writing AFTER
// completing the TCP/TLS handshake but BEFORE the headers come back,
// `client.Do` blocks forever. We hit this in production: a chat goes
// silent mid-conversation, the per-chat taskQueue serializes behind
// the wedged request, every subsequent user message queues too, only
// a pod restart recovers.
//
// DefaultTransport already provides sensible DialContext/Timeout
// (30s), TLSHandshakeTimeout (10s), and IdleConnTimeout (90s) — we
// only need to add ResponseHeaderTimeout. Clone() first because
// mutating DefaultTransport would affect every other consumer in the
// process (it's a documented global shared resource).
//
// 60s is conservative for LLM APIs: response headers come back well
// under 1s on a healthy path; 60s catches a hung connection without
// false-positives on a slow but live network.
func newLLMHTTPClient() *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.ResponseHeaderTimeout = 60 * time.Second
	return &http.Client{Transport: tr}
}

// APIError preserves the HTTP status separately from the provider response
// body so callers can make policy decisions without parsing Error().
type APIError struct {
	StatusCode int
	Body       string
	// Message is a provider-normalized user-facing error extracted from the
	// response body. When set, Error() prefers it over the raw Body.
	Message string
}

func (e *APIError) Error() string {
	if e == nil {
		return "API error"
	}
	if e.Message != "" {
		return fmt.Sprintf("API error %d: %s", e.StatusCode, e.Message)
	}
	return fmt.Sprintf("API error %d: %s", e.StatusCode, e.Body)
}

// contextOverflowMarkers are substrings providers use to signal the request
// exceeded the model's context window. Matched case-insensitively against an
// APIError's message + body. Covers the common OpenAI / Anthropic / vLLM /
// DeepSeek phrasings — the set is a heuristic, not exhaustive.
var contextOverflowMarkers = []string{
	"context_length_exceeded",
	"context length",
	"maximum context",
	"maximum context length",
	"context window",
	"too many tokens",
	"reduce the length",
	"prompt is too long",
	"input is too long",
	"exceeds the maximum",
}

// IsContextOverflow reports whether err is an APIError signalling the request
// overflowed the model's context window. Used by the agent loop to decide
// whether a compact-and-retry is worth attempting (vs. surfacing the error).
// Only 4xx errors qualify — a 5xx is a server fault, not an over-length
// prompt. Returns false for any non-APIError.
func IsContextOverflow(err error) bool {
	if err == nil {
		return false
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr == nil {
		return false
	}
	if apiErr.StatusCode < 400 || apiErr.StatusCode >= 500 {
		return false
	}
	hay := strings.ToLower(apiErr.Message + " " + apiErr.Body)
	for _, m := range contextOverflowMarkers {
		if strings.Contains(hay, m) {
			return true
		}
	}
	return false
}

// Origin tags a Message that was produced by the runtime rather than a
// real user / model exchange. Empty means "this came from the user
// (or the model in response to the user)" — the common case. Hooks
// that filter user-visible history or skip FTS indexing for runtime
// inserts gate on this.
const (
	OriginUser         = "" // default — pre-existing producers stay correct without edits
	OriginGoalContext  = "goal_context"
	OriginSessionReset = "session_reset"
)

// Message represents a chat message.
// When storing in session, keep ALL fields exactly as returned by the LLM
// to ensure prompt cache hits on subsequent turns.
type Message struct {
	Role         string        `json:"role"`
	Content      string        `json:"content,omitempty"`
	ContentParts []ContentPart `json:"content_parts,omitempty"` // multimodal input (user messages)
	ToolCalls    []ToolCall    `json:"tool_calls,omitempty"`
	ToolCallID   string        `json:"tool_call_id,omitempty"`
	Name         string        `json:"name,omitempty"`
	Thinking     string        `json:"thinking,omitempty"`  // model's reasoning (for memory extraction)
	Timestamp    int64         `json:"timestamp,omitempty"` // unix ms, for memory timeline

	// Metadata is UI-only state attached to a tool-role message (e.g.
	// { "sandbox": true } so the chat UI can badge it). Not sent to the
	// LLM — provider.toLLMMessages / anthropic / openai serializers
	// ignore it.
	Metadata map[string]any `json:"metadata,omitempty"`

	// RawAssistant preserves the exact assistant message JSON as returned by the API.
	// When sending history back to the LLM, use this instead of re-serializing from
	// parsed fields — guarantees prompt cache hits by maintaining byte-identical prefix.
	// Only set on role="assistant" messages.
	RawAssistant json.RawMessage `json:"_raw,omitempty"`

	// Origin distinguishes runtime-injected messages from real user /
	// assistant exchanges. Empty (OriginUser) is the default. Runtime
	// origins include /goal continuations and /reset history markers.
	// User-visible history (WebChatHistory) and the FTS index filter
	// on this so synthetic prompts don't pollute either view. Rides
	// as part of the JSONB sessions.messages working set and as a
	// column on the structured session_messages archive.
	Origin string `json:"origin,omitempty"`
}

// TextContent returns the message's user-visible text. Falls back to
// joining the `text` parts of ContentParts when Content is empty —
// which is the shape we store for user messages that arrive with
// attachments (Content="" + ContentParts=[text, image_url, ...]).
// Without this fallback, history/preview/title code that gates on
// `Content != ""` silently drops every multimodal turn.
//
// Also strips the legacy "[Attached: <filename>]\n" breadcrumb that
// older client versions prepended to outgoing chat text. New sends no
// longer add it, but historical sessions still carry it baked into
// stored content; without stripping here the prefix shows up in chat
// bubbles, page titles, and sidebar entries.
func (m Message) TextContent() string {
	if m.Content != "" {
		return StripAttachedPrefix(m.Content)
	}
	var parts []string
	for _, p := range m.ContentParts {
		if p.Type == "text" && p.Text != "" {
			parts = append(parts, p.Text)
		}
	}
	return StripAttachedPrefix(strings.Join(parts, "\n"))
}

// StripAttachedPrefix removes one or more leading "[Attached: …]" tags
// (followed by optional whitespace / newline) from a string. Exposed
// so non-Message callers (e.g. raw store rows in session adapters)
// can apply the same cleanup.
func StripAttachedPrefix(s string) string {
	for {
		if !strings.HasPrefix(s, "[Attached:") {
			break
		}
		end := strings.IndexByte(s, ']')
		if end < 0 {
			break
		}
		s = strings.TrimLeft(s[end+1:], " \t\r\n")
	}
	return s
}

// ContentPart represents a part of multimodal content.
type ContentPart struct {
	Type     string    `json:"type"` // "text" or "image_url"
	Text     string    `json:"text,omitempty"`
	ImageURL *ImageURL `json:"image_url,omitempty"`
}

// ImageURL represents an image URL for vision messages.
type ImageURL struct {
	URL    string `json:"url"`
	Detail string `json:"detail,omitempty"` // "auto", "low", "high"
}

// ToolCall represents a function call requested by the model.
type ToolCall struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"`
	Function FunctionCall `json:"function"`
}

// FunctionCall contains the function name and arguments.
type FunctionCall struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
	// Truncated is set when the arguments JSON was truncated by the
	// upstream LLM (finish_reason=="length") and repaired by the
	// provider layer. It is not serialized on the wire; it is used
	// internally so the agent loop can attach a recovery hint to the
	// tool result instead of injecting a user-visible system note.
	Truncated bool `json:"-"`
}

// Tool describes a tool available to the model.
type Tool struct {
	Type     string       `json:"type"`
	Function ToolFunction `json:"function"`
}

// ToolFunction describes a function tool.
type ToolFunction struct {
	Name        string      `json:"name"`
	Description string      `json:"description"`
	Parameters  interface{} `json:"parameters"`
}

// Usage reports token counts returned by the provider. Zero values are
// fine — admin metering and goal budget treat absent fields as "not
// reported"; downstream consumers that strictly need counts (goal
// budget enforcement) check for the zero-value Usage and fall back to
// unbounded behaviour.
type Usage struct {
	InputTokens         int
	OutputTokens        int
	CacheReadTokens     int // Anthropic prompt-cache hit tokens (read)
	CacheCreationTokens int // Anthropic prompt-cache write tokens
}

// Response is the result of a Chat call.
type Response struct {
	Content      string
	ToolCalls    []ToolCall
	Thinking     string          // model's reasoning/thinking content (extracted for memory)
	Usage        Usage           // token counts for metering (zero when provider didn't report)
	RawAssistant json.RawMessage // exact API response message JSON (for cache-safe replay)
	// FinishReason is the normalized stop reason from the upstream LLM,
	// surfaced so downstream code can react to truncation. Normalized
	// across providers:
	//   "stop"        — natural completion / model decided to stop
	//   "length"      — hit max_tokens / output truncated mid-stream
	//                   (OpenAI "length", Anthropic "max_tokens")
	//   "tool_calls"  — model emitted tool calls and yielded
	//                   (OpenAI "tool_calls", Anthropic "tool_use")
	//   "content_filter" — provider safety filter tripped
	//   ""            — provider didn't report a stop reason
	// Truncated tool_calls in particular need special handling: their
	// Arguments JSON is almost certainly malformed and downstream
	// json.Unmarshal will fail without repair. See JSONRepairToolArgs.
	FinishReason string
}

// HasToolCalls returns true if the response contains tool calls.
func (r *Response) HasToolCalls() bool {
	return len(r.ToolCalls) > 0
}

// StreamChunk represents a single chunk from a streaming response.
type StreamChunk struct {
	Content   string
	ToolCalls []ToolCall
	Done      bool
	// Thinking is emitted once at message_stop (if the model produced any)
	// so callers can persist it alongside the final assistant message —
	// required so the next turn can echo content[].thinking back to
	// extended-thinking providers (Anthropic + DeepSeek /anthropic compat).
	Thinking          string
	ThinkingSignature string
	// Usage is reported on the final (Done) chunk if the provider
	// emitted token counts (Anthropic message_delta.usage, OpenAI
	// usage block). Zero on intermediate chunks.
	Usage Usage
	// RawAssistant is the fully-serialized assistant message in the
	// provider's wire format, emitted on the final (Done) chunk. When
	// set, callers should persist it verbatim onto Message.RawAssistant
	// instead of reconstructing — required so DeepSeek (OpenAI-compat
	// thinking mode) sees the correct top-level `reasoning_content` on
	// replay, which it does not auto-generate.
	RawAssistant json.RawMessage
	// FinishReason mirrors Response.FinishReason and is reported on the
	// final (Done=true) chunk only. Same normalized set: "stop" /
	// "length" / "tool_calls" / "content_filter" / "".
	FinishReason string
}

// StreamReader reads streaming chunks from an LLM response.
type StreamReader struct {
	ch  chan StreamChunk
	err error
}

// NewStreamReader creates a new StreamReader with the given channel.
func NewStreamReader(ch chan StreamChunk) *StreamReader {
	return &StreamReader{ch: ch}
}

// Next returns the next chunk and whether more chunks are available.
func (r *StreamReader) Next() (StreamChunk, bool) {
	chunk, ok := <-r.ch
	return chunk, ok
}

// Err returns any error that occurred during streaming.
func (r *StreamReader) Err() error {
	return r.err
}

// SetErr sets the error on the stream reader.
func (r *StreamReader) SetErr(err error) {
	r.err = err
}

// StreamHook is called once after the final (Done=true) chunk is read
// from a StreamReader. It receives the final chunk (nil on error) and
// the stream's terminal error. Used by the observability layer to close
// generation spans without modifying the agent loop.
type StreamHook func(final *StreamChunk, readErr error)

// WrapStreamReaderWithHook wraps sr so that hook is called after the
// last chunk has been consumed. The wrapper is transparent to callers —
// all Next/Err semantics are preserved.
func WrapStreamReaderWithHook(sr *StreamReader, hook StreamHook) *StreamReader {
	if sr == nil || hook == nil {
		return sr
	}
	out := make(chan StreamChunk, cap(sr.ch)+1)
	wrapped := &StreamReader{ch: out}
	go func() {
		var last StreamChunk
		for {
			chunk, ok := <-sr.ch
			if !ok {
				break
			}
			last = chunk
			out <- chunk
		}
		close(out)
		var finalPtr *StreamChunk
		if last.Done {
			finalPtr = &last
		}
		hook(finalPtr, sr.err)
		wrapped.err = sr.err
	}()
	return wrapped
}

// Provider is the LLM provider interface.
type Provider interface {
	Chat(ctx context.Context, messages []Message, tools []Tool, model string, maxTokens int, temperature float64) (*Response, error)
	ChatStream(ctx context.Context, messages []Message, tools []Tool, model string, maxTokens int, temperature float64) (*StreamReader, error)
}

// StripProviderPrefix removes the "provider/" prefix from a model string.
// e.g. "minimax-coding-plan/MiniMax-M2.7" -> "MiniMax-M2.7"
func StripProviderPrefix(model string) string {
	if idx := strings.Index(model, "/"); idx >= 0 {
		return model[idx+1:]
	}
	return model
}

// SplitProviderModel splits "<providerKey>/<modelId>" into its two parts.
// When there's no slash (model uses the shared provider with no per-agent
// override), the first return is "" and the model name comes back
// unchanged. Inverse of "prov + / + model".
func SplitProviderModel(s string) (provider, model string) {
	if idx := strings.Index(s, "/"); idx >= 0 {
		return s[:idx], s[idx+1:]
	}
	return "", s
}

// NewProvider creates a Provider based on apiType.
// "anthropic-messages" creates an Anthropic provider, anything else creates OpenAI-compatible.
func NewProvider(apiKey, apiBase, apiType string) Provider {
	if apiType == "anthropic-messages" {
		return NewAnthropic(apiKey, apiBase)
	}
	return NewOpenAIWithAPIType(apiKey, apiBase, apiType)
}

func NewProviderForConfig(name string, pc config.ProviderConfig) Provider {
	pc = config.ApplyProviderDefaults(name, pc)
	if pc.APIType == "anthropic-messages" {
		return NewAnthropic(pc.APIKey, pc.APIBase)
	}
	opts := openAIOptionsForConfig(pc)
	return NewOpenAIWithAPIType(pc.APIKey, pc.APIBase, pc.APIType, opts...)
}

func openAIOptionsForConfig(pc config.ProviderConfig) []OpenAIOption {
	var opts []OpenAIOption
	if header := config.ProviderWorkcodeHeader(pc); header != "" {
		opts = append(opts, WithOpenAIWorkcodeHeader(header))
	}
	if env := config.ErrorEnvelopeForVendor(pc.VendorID); env != nil && env.Enabled {
		opts = append(opts, WithErrorEnvelope(env))
	}
	return opts
}
