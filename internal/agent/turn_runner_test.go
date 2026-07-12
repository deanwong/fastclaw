package agent

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/agent/tools"
	"github.com/fastclaw-ai/fastclaw/internal/bus"
	"github.com/fastclaw-ai/fastclaw/internal/observability"
	"github.com/fastclaw-ai/fastclaw/internal/provider"
	"github.com/fastclaw-ai/fastclaw/internal/session"
)

type fakeModelCaller struct {
	responses []*provider.Response
	requests  []ModelCallRequest
	calls     int
}

func (f *fakeModelCaller) Complete(_ context.Context, req ModelCallRequest) (*provider.Response, error) {
	f.requests = append(f.requests, req)
	if f.calls >= len(f.responses) {
		return &provider.Response{Content: "default"}, nil
	}
	resp := f.responses[f.calls]
	f.calls++
	return resp, nil
}

type fakeToolExecutor struct {
	results []toolCallResult
}

func (f fakeToolExecutor) Execute(context.Context, []provider.ToolCall, string) []toolCallResult {
	return f.results
}

type unusedProvider struct{}

func (unusedProvider) Chat(context.Context, []provider.Message, []provider.Tool, string, int, float64) (*provider.Response, error) {
	panic("unusedProvider.Chat should not be called")
}

func (unusedProvider) ChatStream(context.Context, []provider.Message, []provider.Tool, string, int, float64) (*provider.StreamReader, error) {
	panic("unusedProvider.ChatStream should not be called")
}

func TestPadMissingToolResultsPreservesCallsAndPadsMissing(t *testing.T) {
	calls := []provider.ToolCall{
		{ID: "call-1", Function: provider.FunctionCall{Name: "first"}},
		{ID: "call-2", Function: provider.FunctionCall{Name: "second"}},
	}
	results := []toolCallResult{
		{toolCallID: "call-1", toolName: "first", result: "ok"},
	}

	padded := padMissingToolResults(results, calls)
	if len(padded) != len(calls) {
		t.Fatalf("len(padded) = %d, want %d", len(padded), len(calls))
	}
	if padded[0].toolCallID != "call-1" || padded[0].result != "ok" {
		t.Fatalf("first result changed: %+v", padded[0])
	}
	if padded[1].toolCallID != "call-2" || padded[1].toolName != "second" {
		t.Fatalf("missing call not padded with original identity: %+v", padded[1])
	}
	if padded[1].err == nil {
		t.Fatal("missing result err is nil")
	}
	if !strings.Contains(padded[1].result, "did not return a result") {
		t.Fatalf("missing result content = %q", padded[1].result)
	}
}

func TestPadMissingToolResultsLeavesCompleteResultsUntouched(t *testing.T) {
	calls := []provider.ToolCall{
		{ID: "call-1", Function: provider.FunctionCall{Name: "first"}},
	}
	results := []toolCallResult{
		{toolCallID: "call-1", toolName: "first", result: "ok"},
		{toolCallID: "extra", toolName: "extra", result: "extra"},
	}

	padded := padMissingToolResults(results, calls)
	if len(padded) != len(results) {
		t.Fatalf("len(padded) = %d, want %d", len(padded), len(results))
	}
	if padded[1].toolCallID != "extra" {
		t.Fatalf("complete results were rewritten: %+v", padded)
	}
}

func TestTurnRunnerEmitsTextEventsThroughTurnSink(t *testing.T) {
	buffer := NewBufferedTurnSink()
	ctx := ContextWithTurnSink(context.Background(), buffer)
	ag := &Agent{
		name:              "agent-a",
		provider:          unusedProvider{},
		hooks:             NewHookRegistry(),
		maxToolIterations: 1,
	}
	sess := session.NewManager(t.TempDir()).Get("web", "", "chat-1", "")
	runner := turnRunner{
		agent: ag,
		modelCaller: &fakeModelCaller{responses: []*provider.Response{
			{Content: "hello"},
		}},
		toolExecutor: fakeToolExecutor{},
	}
	_, turnHandle := observability.NewNoopTracer().StartTurn(ctx, observability.TurnMeta{})

	result := runner.Run(ctx, bus.InboundMessage{Channel: "web", ChatID: "chat-1"}, preparedTurn{
		sess:       sess,
		turnState:  &tools.TurnState{},
		chatterMem: &Memory{},
	}, turnHandle)

	if result.Reply != "hello" {
		t.Fatalf("reply = %q, want hello", result.Reply)
	}
	events := buffer.Events()
	if len(events) != 2 {
		t.Fatalf("event count = %d, want 2: %#v", len(events), events)
	}
	if events[0].Type != "content" || events[0].Data["content"] != "hello" {
		t.Fatalf("content event = %#v", events[0])
	}
	if events[1].Type != "done" {
		t.Fatalf("done event = %#v", events[1])
	}
}

func TestTurnRunnerEmitsToolEventsThroughTurnSink(t *testing.T) {
	buffer := NewBufferedTurnSink()
	ctx := ContextWithTurnSink(context.Background(), buffer)
	ag := &Agent{
		name:              "agent-a",
		provider:          unusedProvider{},
		hooks:             NewHookRegistry(),
		maxToolIterations: 2,
	}
	sess := session.NewManager(t.TempDir()).Get("web", "", "chat-1", "")
	runner := turnRunner{
		agent: ag,
		modelCaller: &fakeModelCaller{responses: []*provider.Response{
			{ToolCalls: []provider.ToolCall{{
				ID:       "tc-1",
				Function: provider.FunctionCall{Name: "lookup", Arguments: `{"q":"x"}`},
			}}},
			{Content: "done"},
		}},
		toolExecutor: fakeToolExecutor{results: []toolCallResult{{
			toolCallID: "tc-1",
			toolName:   "lookup",
			result:     "tool output",
		}}},
	}
	_, turnHandle := observability.NewNoopTracer().StartTurn(ctx, observability.TurnMeta{})

	result := runner.Run(ctx, bus.InboundMessage{Channel: "web", ChatID: "chat-1"}, preparedTurn{
		sess:       sess,
		turnState:  &tools.TurnState{},
		chatterMem: &Memory{},
	}, turnHandle)

	if result.Reply != "done" {
		t.Fatalf("reply = %q, want done", result.Reply)
	}
	var sawToolCall, sawToolResult bool
	for _, event := range buffer.Events() {
		switch event.Type {
		case "tool_call":
			sawToolCall = event.Data["id"] == "tc-1" && event.Data["name"] == "lookup"
		case "tool_result":
			sawToolResult = event.Data["id"] == "tc-1" && event.Data["result"] == "tool output"
		}
	}
	if !sawToolCall {
		t.Fatal("missing tool_call event in TurnSink")
	}
	if !sawToolResult {
		t.Fatal("missing tool_result event in TurnSink")
	}
}

func TestAfterToolCallHookReceivesToolArgsAndID(t *testing.T) {
	ctx := context.Background()
	call := provider.ToolCall{
		ID:   "call-1",
		Type: "function",
		Function: provider.FunctionCall{
			Name:      "echo_tool",
			Arguments: `{"input":"hello"}`,
		},
	}

	var gotArgs string
	var gotToolCallID string
	hooks := NewHookRegistry()
	hooks.Register(AfterToolCall, func(_ context.Context, hc *HookContext) {
		gotArgs = hc.ToolArgs
		gotToolCallID = hc.ToolCallID
	})

	ag := &Agent{
		name:                 "agent-a",
		provider:             unusedProvider{},
		hooks:                hooks,
		registry:             tools.NewRegistry("", ""),
		maxParallelToolCalls: 1,
	}
	sess := session.NewManager(t.TempDir()).Get("web", "", "chat-1", "")
	runner := turnRunner{
		agent: ag,
		toolExecutor: fakeToolExecutor{results: []toolCallResult{{
			toolCallID: "call-1",
			toolName:   "echo_tool",
			result:     "ok",
		}}},
	}
	state := &turnRunState{}
	turnState := &tools.TurnState{WorkingDir: t.TempDir()}
	msgs := []provider.Message{}

	runner.executeTools(ctx, bus.InboundMessage{Channel: "web", ChatID: "chat-1"}, sess, turnState, state, []provider.ToolCall{call}, &msgs)

	if gotArgs != `{"input":"hello"}` {
		t.Fatalf("after_tool_call ToolArgs = %q", gotArgs)
	}
	if gotToolCallID != "call-1" {
		t.Fatalf("after_tool_call ToolCallID = %q", gotToolCallID)
	}
}

func TestTurnRunnerCoreDisablesToolsAfterFailedRounds(t *testing.T) {
	toolCall := provider.ToolCall{
		ID:       "tc-1",
		Function: provider.FunctionCall{Name: "lookup", Arguments: `{"q":"x"}`},
	}
	model := &fakeModelCaller{responses: []*provider.Response{
		{ToolCalls: []provider.ToolCall{toolCall}},
		{ToolCalls: []provider.ToolCall{toolCall}},
		{ToolCalls: []provider.ToolCall{toolCall}},
		{Content: "best effort"},
	}}
	ag := &Agent{
		name:                 "agent-a",
		provider:             unusedProvider{},
		hooks:                NewHookRegistry(),
		registry:             tools.NewRegistry("", ""),
		maxToolIterations:    4,
		maxParallelToolCalls: 1,
	}
	sess := session.NewManager(t.TempDir()).Get("web", "", "chat-1", "")
	runner := turnRunner{
		agent:       ag,
		modelCaller: model,
		toolExecutor: fakeToolExecutor{results: []toolCallResult{{
			toolCallID: "tc-1",
			toolName:   "lookup",
			result:     "",
			err:        errors.New("boom"),
		}}},
	}
	_, turnHandle := observability.NewNoopTracer().StartTurn(context.Background(), observability.TurnMeta{})

	result := runner.Run(context.Background(), bus.InboundMessage{Channel: "web", ChatID: "chat-1"}, preparedTurn{
		sess:       sess,
		turnState:  &tools.TurnState{},
		chatterMem: &Memory{},
		toolDefs: []provider.Tool{{
			Type: "function",
			Function: provider.ToolFunction{
				Name: "lookup",
			},
		}},
	}, turnHandle)

	if result.Reply != "best effort" {
		t.Fatalf("reply = %q, want best effort", result.Reply)
	}
	if len(model.requests) != 4 {
		t.Fatalf("model call count = %d, want 4", len(model.requests))
	}
	if len(model.requests[2].Tools) == 0 {
		t.Fatal("tools disabled too early")
	}
	if model.requests[3].Tools != nil {
		t.Fatalf("last request tools = %#v, want nil", model.requests[3].Tools)
	}
}

func TestTurnRunnerStopsToolsAfterTerminalToolError(t *testing.T) {
	toolCall := provider.ToolCall{
		ID:       "tc-1",
		Function: provider.FunctionCall{Name: "write_file", Arguments: `{"path":"x","content":"y"}`},
	}
	model := &fakeModelCaller{responses: []*provider.Response{
		{ToolCalls: []provider.ToolCall{toolCall}},
		{Content: "Workspace quota is exceeded. Please free space or ask an admin to raise the limit."},
	}}
	ag := &Agent{
		name:                 "agent-a",
		provider:             unusedProvider{},
		hooks:                NewHookRegistry(),
		registry:             tools.NewRegistry("", ""),
		maxToolIterations:    4,
		maxParallelToolCalls: 1,
	}
	sess := session.NewManager(t.TempDir()).Get("web", "", "chat-1", "")
	runner := turnRunner{
		agent:       ag,
		modelCaller: model,
		toolExecutor: fakeToolExecutor{results: []toolCallResult{{
			toolCallID: "tc-1",
			toolName:   "write_file",
			result:     "workspace: quota exceeded",
			err:        tools.TerminalToolError(tools.ToolErrorQuotaExceeded, errors.New("workspace: quota exceeded")),
		}}},
	}
	_, turnHandle := observability.NewNoopTracer().StartTurn(context.Background(), observability.TurnMeta{})

	result := runner.Run(context.Background(), bus.InboundMessage{Channel: "web", ChatID: "chat-1"}, preparedTurn{
		sess:       sess,
		turnState:  &tools.TurnState{},
		chatterMem: &Memory{},
		toolDefs: []provider.Tool{{
			Type: "function",
			Function: provider.ToolFunction{
				Name: "write_file",
			},
		}},
	}, turnHandle)

	if result.TerminationReason != TurnTerminationReasonTerminalTool {
		t.Fatalf("termination reason = %q, want %q", result.TerminationReason, TurnTerminationReasonTerminalTool)
	}
	last := sess.GetMessages()[len(sess.GetMessages())-1]
	if got := last.Metadata["terminationReason"]; got != string(TurnTerminationReasonTerminalTool) {
		t.Fatalf("assistant metadata terminationReason = %#v, want %q", got, TurnTerminationReasonTerminalTool)
	}
	if _, ok := last.Metadata["iterationCapReached"]; ok {
		t.Fatalf("assistant metadata unexpectedly includes iterationCapReached: %#v", last.Metadata)
	}
	if len(model.requests) != 2 {
		t.Fatalf("model call count = %d, want 2", len(model.requests))
	}
	if model.requests[1].Tools != nil {
		t.Fatalf("final request tools = %#v, want nil", model.requests[1].Tools)
	}
	if !strings.Contains(result.Reply, "quota") {
		t.Fatalf("reply = %q, want quota explanation", result.Reply)
	}
}
