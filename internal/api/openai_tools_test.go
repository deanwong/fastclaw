package api

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/agent"
	"github.com/fastclaw-ai/fastclaw/internal/bus"
	"github.com/fastclaw-ai/fastclaw/internal/config"
	"github.com/fastclaw-ai/fastclaw/internal/provider"
)

func TestOpenAIChatToolTraceReturnsCurrentTurnToolOutput(t *testing.T) {
	ag := agent.NewAgent(config.ResolvedAgent{
		ID:        "agent-a",
		UserID:    "owner-user",
		Home:      t.TempDir(),
		Workspace: t.TempDir(),
		Model:     "test/model",
	}, nil, nil, t.TempDir())
	msg := bus.InboundMessage{Channel: "web", ChatID: "session-1"}
	sess := ag.Sessions().Get(msg.Channel, msg.AccountID, msg.ChatID, msg.ProjectID)
	call := provider.ToolCall{
		ID:   "call-1",
		Type: "function",
		Function: provider.FunctionCall{
			Name:      "read_file",
			Arguments: `{"path":"SOUL.md"}`,
		},
	}
	sess.Append(provider.Message{Role: "user", Content: "read it"})
	sess.Append(provider.Message{Role: "assistant", ToolCalls: []provider.ToolCall{call}})
	sess.Append(provider.Message{Role: "tool", ToolCallID: "call-1", Name: "read_file", Content: "contents"})
	sess.Append(provider.Message{Role: "assistant", Content: "done"})

	trace := openAIChatToolTrace(ag, msg)
	if len(trace.ToolCalls) != 1 || trace.ToolCalls[0].ID != "call-1" {
		t.Fatalf("ToolCalls = %+v, want call-1", trace.ToolCalls)
	}
	if len(trace.ToolOutputs) != 1 || trace.ToolOutputs[0].Content != "contents" {
		t.Fatalf("ToolOutputs = %+v, want contents", trace.ToolOutputs)
	}
}

func TestFullResponseIncludesToolCallsAndOutputs(t *testing.T) {
	rec := httptest.NewRecorder()
	call := provider.ToolCall{
		ID:   "call-1",
		Type: "function",
		Function: provider.FunctionCall{
			Name:      "read_file",
			Arguments: `{"path":"SOUL.md"}`,
		},
	}

	(&Server{}).fullResponse(rec, "done", "chatcmpl-1", "test/model", 123, "s-test", chatCompletionToolTrace{
		ToolCalls:   []provider.ToolCall{call},
		ToolOutputs: []chatToolOutput{{ToolCallID: "call-1", Name: "read_file", Content: "contents"}},
	})

	var resp chatCompletionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	msg := resp.Choices[0].Message
	if len(msg.ToolCalls) != 1 || msg.ToolCalls[0].Function.Name != "read_file" {
		t.Fatalf("message.tool_calls = %+v", msg.ToolCalls)
	}
	if len(msg.ToolOutputs) != 1 || msg.ToolOutputs[0].ToolCallID != "call-1" {
		t.Fatalf("message.tool_outputs = %+v", msg.ToolOutputs)
	}
}

func TestSSEToolCallChunkIncludesOpenAIDeltaShape(t *testing.T) {
	rec := httptest.NewRecorder()
	call := provider.ToolCall{
		ID:   "call-1",
		Type: "function",
		Function: provider.FunctionCall{
			Name:      "read_file",
			Arguments: `{"path":"SOUL.md"}`,
		},
	}

	(&Server{}).writeSSEToolCallChunk(rec, "chatcmpl-1", "test/model", 123, []provider.ToolCall{call})

	payload := strings.TrimPrefix(strings.TrimSpace(rec.Body.String()), "data: ")
	var chunk chatCompletionChunk
	if err := json.NewDecoder(bytes.NewBufferString(payload)).Decode(&chunk); err != nil {
		t.Fatalf("decode chunk: %v\n%s", err, payload)
	}
	calls := chunk.Choices[0].Delta.ToolCalls
	if len(calls) != 1 || calls[0].Index != 0 || calls[0].ID != "call-1" {
		t.Fatalf("delta.tool_calls = %+v", calls)
	}
	if calls[0].Function.Name != "read_file" {
		t.Fatalf("delta.tool_calls[0].function = %+v", calls[0].Function)
	}
}
