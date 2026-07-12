package plugin

import (
	"encoding/json"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/agent"
	"github.com/fastclaw-ai/fastclaw/internal/provider"
)

func TestBuildHookFireParamsIncludesThinkingAndResponseToolCalls(t *testing.T) {
	call := provider.ToolCall{
		ID:   "call-1",
		Type: "function",
		Function: provider.FunctionCall{
			Name:      "web_fetch",
			Arguments: `{"url":"https://example.com"}`,
		},
	}

	params := buildHookFireParams("after_model_call", &agent.HookContext{
		AgentName: "agent-1",
		Point:     agent.AfterModelCall,
		Messages: []provider.Message{
			{Role: "user", Content: "look this up"},
			{
				Role:      "assistant",
				Content:   "I need to inspect the page first.",
				Thinking:  "The user asks for a current fact, so fetch first.",
				ToolCalls: []provider.ToolCall{call},
			},
		},
		Response: &provider.Response{
			Content:   "I need to inspect the page first.",
			Thinking:  "The user asks for a current fact, so fetch first.",
			ToolCalls: []provider.ToolCall{call},
		},
	})

	if params.Messages[1].Thinking != "The user asks for a current fact, so fetch first." {
		t.Fatalf("message thinking not serialized: %+v", params.Messages[1])
	}
	if params.Response == nil {
		t.Fatal("response missing")
	}
	if params.Response.Thinking != "The user asks for a current fact, so fetch first." {
		t.Fatalf("response thinking = %q", params.Response.Thinking)
	}
	if len(params.Response.ToolCalls) == 0 {
		t.Fatal("response tool_calls missing")
	}
	var got []provider.ToolCall
	if err := json.Unmarshal(params.Response.ToolCalls, &got); err != nil {
		t.Fatalf("response tool_calls invalid json: %v", err)
	}
	if len(got) != 1 || got[0].Function.Name != "web_fetch" {
		t.Fatalf("response tool_calls = %+v", got)
	}
}

func TestBuildHookFireParamsIncludesToolCallID(t *testing.T) {
	params := buildHookFireParams("after_tool_call", &agent.HookContext{
		AgentName:  "agent-1",
		Point:      agent.AfterToolCall,
		ToolName:  "web_fetch",
		ToolArgs:  `{"url":"https://example.com"}`,
		ToolResult: "ok",
		ToolCallID: "call-1",
	})

	if params.ToolCallID != "call-1" {
		t.Fatalf("ToolCallID = %q", params.ToolCallID)
	}
}

func TestHookMessagesToProviderPreservesThinking(t *testing.T) {
	msgs := hookMessagesToProvider([]HookMessage{
		{Role: "assistant", Content: "planning", Thinking: "private planning text"},
	})

	if len(msgs) != 1 {
		t.Fatalf("len(msgs) = %d", len(msgs))
	}
	if msgs[0].Thinking != "private planning text" {
		t.Fatalf("Thinking = %q", msgs[0].Thinking)
	}
}
