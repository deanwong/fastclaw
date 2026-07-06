package api

import (
	"encoding/json"

	"github.com/fastclaw-ai/fastclaw/internal/agent"
	"github.com/fastclaw-ai/fastclaw/internal/provider"
)

// chatCompletionRequest mirrors the OpenAI chat completion request.
//
// User is OpenAI's standard "end-user identifier" field. When the
// request authenticates with an api_key, a non-empty value triggers
// rebinding the request identity to a fastclaw app_user keyed on
// (apikey_id, user) so sessions and agent_files partition per
// end-user. Clients that prefer a header-only contract can use x-end-user
// instead — both arrive at the same code path.
type chatCompletionRequest struct {
	Model    string        `json:"model"`
	Messages []chatMessage `json:"messages"`
	Stream   *bool         `json:"stream,omitempty"`
	User     string        `json:"user,omitempty"`
	// AgentID lets the caller pick the agent in the request body instead of
	// (or in addition to) the `x-agent-id` header. Body wins when both are
	// set.
	AgentID string `json:"agent_id,omitempty"`
	// Params is a fastclaw extension: a freeform structured-parameter
	// blob the calling app submits alongside the chat.
	Params map[string]any `json:"params,omitempty"`
	// Images and ImageURLs are URL-only image attachments for the current turn.
	Images    []string `json:"images,omitempty"`
	ImageURLs []string `json:"imageUrls,omitempty"`
	// Attachments references uploaded workspace files or URL-only files.
	Attachments []attachmentRequest `json:"attachments,omitempty"`
	// Tools and ToolChoice are accepted for OpenAI compatibility. The
	// current agent runtime uses the agent's configured tools; these are
	// retained at the protocol boundary so unsupported clients are not
	// rejected while the logic layer evolves.
	Tools      json.RawMessage `json:"tools,omitempty"`
	ToolChoice json.RawMessage `json:"tool_choice,omitempty"`
}

// attachmentRequest is the wire form of a single attachment.
type attachmentRequest struct {
	URL  string `json:"url,omitempty"`
	Path string `json:"path,omitempty"`
	Name string `json:"name,omitempty"`
}

func (r chatCompletionRequest) urlAttachments() []agent.Attachment {
	n := len(r.Images) + len(r.ImageURLs) + len(r.Attachments)
	if n == 0 {
		return nil
	}
	out := make([]agent.Attachment, 0, n)
	for _, u := range r.Images {
		out = append(out, agent.Attachment{URL: u})
	}
	for _, u := range r.ImageURLs {
		out = append(out, agent.Attachment{URL: u})
	}
	for _, a := range r.Attachments {
		if a.URL == "" {
			continue
		}
		out = append(out, agent.Attachment{URL: a.URL, Name: a.Name})
	}
	return out
}

func (r chatCompletionRequest) workspaceAttachments() []attachmentRequest {
	if len(r.Attachments) == 0 {
		return nil
	}
	out := make([]attachmentRequest, 0, len(r.Attachments))
	for _, a := range r.Attachments {
		if a.Path == "" {
			continue
		}
		out = append(out, a)
	}
	return out
}

func (r chatCompletionRequest) inlineImageURLs() []string {
	if len(r.Images) == 0 && len(r.ImageURLs) == 0 {
		return nil
	}
	out := make([]string, 0, len(r.Images)+len(r.ImageURLs))
	out = append(out, r.Images...)
	out = append(out, r.ImageURLs...)
	return out
}

type chatMessage struct {
	Role        string              `json:"role"`
	Content     string              `json:"content"`
	ToolCalls   []provider.ToolCall `json:"tool_calls,omitempty"`
	ToolCallID  string              `json:"tool_call_id,omitempty"`
	ToolOutputs []chatToolOutput    `json:"tool_outputs,omitempty"`
}

type chatToolOutput struct {
	ToolCallID string         `json:"tool_call_id"`
	Name       string         `json:"name,omitempty"`
	Content    string         `json:"content"`
	Metadata   map[string]any `json:"metadata,omitempty"`
}

type chatCompletionToolTrace struct {
	ToolCalls   []provider.ToolCall
	ToolOutputs []chatToolOutput
}

// chatCompletionChunk is a single SSE chunk in streaming mode.
type chatCompletionChunk struct {
	ID         string        `json:"id"`
	Object     string        `json:"object"`
	Created    int64         `json:"created"`
	Model      string        `json:"model"`
	SessionKey string        `json:"session_key,omitempty"`
	Choices    []chunkChoice `json:"choices"`
}

type chunkChoice struct {
	Index        int        `json:"index"`
	Delta        chunkDelta `json:"delta"`
	FinishReason *string    `json:"finish_reason"`
}

type chunkDelta struct {
	Role        string              `json:"role,omitempty"`
	Content     string              `json:"content,omitempty"`
	ToolCalls   []chatToolCallDelta `json:"tool_calls,omitempty"`
	ToolOutputs []chatToolOutput    `json:"tool_outputs,omitempty"`
}

type chatToolCallDelta struct {
	Index    int                   `json:"index"`
	ID       string                `json:"id,omitempty"`
	Type     string                `json:"type,omitempty"`
	Function provider.FunctionCall `json:"function,omitempty"`
}

// chatCompletionResponse is the non-streaming response.
type chatCompletionResponse struct {
	ID         string             `json:"id"`
	Object     string             `json:"object"`
	Created    int64              `json:"created"`
	Model      string             `json:"model"`
	SessionKey string             `json:"session_key,omitempty"`
	Choices    []completionChoice `json:"choices"`
	Usage      completionUsage    `json:"usage"`
}

type completionChoice struct {
	Index        int         `json:"index"`
	Message      chatMessage `json:"message"`
	FinishReason string      `json:"finish_reason"`
}

type completionUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}
