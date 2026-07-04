package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/agent/tools"
	"github.com/fastclaw-ai/fastclaw/internal/bus"
	"github.com/fastclaw-ai/fastclaw/internal/observability"
	"github.com/fastclaw-ai/fastclaw/internal/provider"
	"github.com/fastclaw-ai/fastclaw/internal/session"
	"github.com/fastclaw-ai/fastclaw/internal/store"
)

func TestCapToolResultContentLeavesSmallOutputUntouched(t *testing.T) {
	content := "small output"

	got := capToolResultContent(content, toolResultArtifactInfo{})

	if got != content {
		t.Fatalf("got %q, want original content", got)
	}
}

func TestCapToolResultContentKeepsHeadTailAndNotice(t *testing.T) {
	content := strings.Repeat("h", toolResultHeadBytes) +
		strings.Repeat("m", 1234) +
		strings.Repeat("t", toolResultTailBytes)

	got := capToolResultContent(content, toolResultArtifactInfo{})

	if !strings.Contains(got, "Tool output truncated") {
		t.Fatalf("missing truncation notice: %q", got[:128])
	}
	if !strings.Contains(got, "original output was 263378 bytes") {
		t.Fatalf("notice does not include original size: %q", got[:160])
	}
	if !strings.Contains(got, "bytes omitted") {
		t.Fatalf("missing omitted byte count")
	}
	if !strings.Contains(got, strings.Repeat("h", 128)) {
		t.Fatalf("head content not preserved")
	}
	if !strings.HasSuffix(got, strings.Repeat("t", toolResultTailBytes)) {
		t.Fatalf("tail content not preserved")
	}
	if len(got) > maxToolResultBytes {
		t.Fatalf("capped output length = %d, want max %d", len(got), maxToolResultBytes)
	}
}

func TestTurnRunnerCapsToolResultBeforePersistenceEventsAndNextModelCall(t *testing.T) {
	buffer := NewBufferedTurnSink()
	ctx := ContextWithTurnSink(context.Background(), buffer)
	ctx = store.WithTurnID(ctx, "turn-1")
	toolCall := provider.ToolCall{
		ID:       "tc-1",
		Function: provider.FunctionCall{Name: "exec", Arguments: `{"command":"spam"}`},
	}
	largeOutput := strings.Repeat("h", toolResultHeadBytes) +
		strings.Repeat("m", 4096) +
		strings.Repeat("t", toolResultTailBytes)
	model := &fakeModelCaller{responses: []*provider.Response{
		{ToolCalls: []provider.ToolCall{toolCall}},
		{Content: "done"},
	}}
	ag := &Agent{
		name:                 "agent-a",
		provider:             unusedProvider{},
		hooks:                NewHookRegistry(),
		registry:             tools.NewRegistry("", ""),
		maxToolIterations:    2,
		maxParallelToolCalls: 1,
	}
	workDir := t.TempDir()
	sess := session.NewManager(t.TempDir()).Get("web", "", "chat-1", "")
	runner := turnRunner{
		agent:       ag,
		modelCaller: model,
		toolExecutor: fakeToolExecutor{results: []toolCallResult{{
			toolCallID: "tc-1",
			toolName:   "exec",
			result:     largeOutput,
		}}},
	}
	_, turnHandle := observability.NewNoopTracer().StartTurn(ctx, observability.TurnMeta{})

	result := runner.Run(ctx, bus.InboundMessage{Channel: "web", ChatID: "chat-1"}, preparedTurn{
		sess:       sess,
		turnState:  &tools.TurnState{WorkingDir: workDir, SessionID: "session-1"},
		chatterMem: &Memory{},
		toolDefs: []provider.Tool{{
			Type: "function",
			Function: provider.ToolFunction{
				Name: "exec",
			},
		}},
	}, turnHandle)

	if result.Reply != "done" {
		t.Fatalf("reply = %q, want done", result.Reply)
	}
	var toolMessage provider.Message
	for _, msg := range sess.GetMessages() {
		if msg.Role == "tool" {
			toolMessage = msg
			break
		}
	}
	assertCappedToolResult(t, "session message", toolMessage.Content)

	var eventResult string
	for _, event := range buffer.Events() {
		if event.Type == "tool_result" {
			eventResult, _ = event.Data["result"].(string)
			break
		}
	}
	assertCappedToolResult(t, "tool_result event", eventResult)

	if len(model.requests) < 2 {
		t.Fatalf("model requests = %d, want at least 2", len(model.requests))
	}
	var replayedTool string
	for _, msg := range model.requests[1].Messages {
		if msg.Role == "tool" {
			replayedTool = msg.Content
			break
		}
	}
	assertCappedToolResult(t, "next model request", replayedTool)

	artifactPath := filepath.Join(workDir, "tool-results", "turn-1", "exec-tc-1.log")
	info, err := os.Stat(artifactPath)
	if err != nil {
		t.Fatalf("stat artifact: %v", err)
	}
	if info.Size() > maxToolResultArtifact {
		t.Fatalf("artifact size = %d, want max %d", info.Size(), maxToolResultArtifact)
	}
	data, err := os.ReadFile(artifactPath)
	if err != nil {
		t.Fatalf("read artifact: %v", err)
	}
	if !strings.Contains(string(data), strings.Repeat("m", 4096)) {
		t.Fatalf("artifact does not preserve full middle output")
	}
}

func assertCappedToolResult(t *testing.T, name, content string) {
	t.Helper()
	if content == "" {
		t.Fatalf("%s is empty", name)
	}
	if !strings.Contains(content, "Tool output truncated") {
		t.Fatalf("%s missing truncation notice", name)
	}
	if !strings.Contains(content, "Full output artifact: tool-results/turn-1/exec-tc-1.log") {
		t.Fatalf("%s missing relative artifact path: %q", name, content[:256])
	}
	if strings.Contains(content, "/tool-results/") || strings.Contains(content, "\\tool-results\\") {
		t.Fatalf("%s leaked full artifact path", name)
	}
	if strings.Contains(content, strings.Repeat("m", 4096)) {
		t.Fatalf("%s still contains omitted middle output", name)
	}
	if len(content) > maxToolResultBytes {
		t.Fatalf("%s length = %d, want max %d", name, len(content), maxToolResultBytes)
	}
}

func TestToolResultArtifactPathSanitizesParts(t *testing.T) {
	path := toolResultArtifactPath(toolResultArtifactRequest{
		TurnID:     "../turn/1",
		ToolName:   "exec && rm",
		ToolCallID: "../../tc:1",
	})

	if path != "tool-results/turn_1/exec_rm-tc_1.log" {
		t.Fatalf("path = %q", path)
	}
	if filepath.IsAbs(path) || strings.Contains(path, "..") {
		t.Fatalf("unsafe path = %q", path)
	}
}

func TestToolResultArtifactBytesHardLimit(t *testing.T) {
	content := strings.Repeat("x", maxToolResultArtifact+1024)

	data, truncated := toolResultArtifactBytes(content)

	if !truncated {
		t.Fatal("artifact should be truncated")
	}
	if len(data) != maxToolResultArtifact {
		t.Fatalf("artifact bytes = %d, want %d", len(data), maxToolResultArtifact)
	}
	text := string(data)
	if !strings.HasPrefix(text, "[System notice] Tool output artifact truncated") {
		t.Fatalf("missing artifact truncation notice")
	}
	if !strings.Contains(text, "bytes omitted from artifact") {
		t.Fatalf("missing artifact omitted marker")
	}
}
