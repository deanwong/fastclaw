package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/codeany-ai/open-agent-sdk-go/costtracker"
	sdktools "github.com/codeany-ai/open-agent-sdk-go/tools"
	sdktypes "github.com/codeany-ai/open-agent-sdk-go/types"

	"github.com/fastclaw-ai/fastclaw/internal/agent/tools"
	"github.com/fastclaw-ai/fastclaw/internal/observability"
	"github.com/fastclaw-ai/fastclaw/internal/provider"
)

// skillExecPattern matches /skills/<name>/... paths in exec commands.
var skillExecPattern = regexp.MustCompile(`/skills/([^/]+)/`)

// detectSkillExec extracts the skill name from an exec command that
// references a /skills/<name>/... path. Returns ("", false) when no
// skill path is found.
func detectSkillExec(command string) (string, bool) {
	m := skillExecPattern.FindStringSubmatch(command)
	if len(m) >= 2 {
		return m[1], true
	}
	// Also match skill paths by basename when running python /path/to/skills/<name>/main.py
	base := filepath.Base(command)
	if base == "main.py" || base == "main.sh" || base == "index.js" {
		return detectSkillExecFromArgs(command)
	}
	return "", false
}

func detectSkillExecFromArgs(command string) (string, bool) {
	parts := strings.Fields(command)
	for _, p := range parts {
		if m := skillExecPattern.FindStringSubmatch(p); len(m) >= 2 {
			return m[1], true
		}
	}
	return "", false
}

// readOnlyTools lists tools that are safe to run concurrently.
var readOnlyTools = map[string]bool{
	"read_file":     true,
	"list_dir":      true,
	"web_fetch":     true,
	"web_search":    true,
	"memory_search": true,
	"load_skill":    true,
}

// toolAdapter wraps a FastClaw tool as an SDK Tool interface.
type toolAdapter struct {
	name        string
	description string
	params      interface{}
	registry    *tools.Registry
	tracer      observability.RuntimeTracer
	cfg         observability.Config // gates payload capture
}

func (t *toolAdapter) Name() string        { return t.name }
func (t *toolAdapter) Description() string { return t.description }

func (t *toolAdapter) InputSchema() sdktypes.ToolInputSchema {
	// Convert FastClaw params (interface{}) to SDK ToolInputSchema
	if t.params == nil {
		return sdktypes.ToolInputSchema{Type: "object"}
	}
	data, err := json.Marshal(t.params)
	if err != nil {
		return sdktypes.ToolInputSchema{Type: "object"}
	}
	var schema sdktypes.ToolInputSchema
	if err := json.Unmarshal(data, &schema); err != nil {
		return sdktypes.ToolInputSchema{Type: "object"}
	}
	return schema
}

func (t *toolAdapter) Call(ctx context.Context, input map[string]interface{}, tCtx *sdktypes.ToolUseContext) (*sdktypes.ToolResult, error) {
	// Observability: tool span.
	tracer := t.tracer
	if tracer == nil {
		tracer = observability.NewNoopTracer()
	}

	// Determine span name — use skill-aware names for load_skill and skill exec.
	spanName := "tool." + t.name
	spanAttrs := map[string]any{
		observability.AttrFCToolName: t.name,
	}

	// For exec, detect if a skill is being invoked.
	var skillNameForExec string
	if t.name == "exec" {
		if cmd, ok := input["command"].(string); ok {
			if skillName, ok2 := detectSkillExec(cmd); ok2 {
				skillNameForExec = skillName
				spanName = "skill.exec(" + skillName + ")"
				spanAttrs[observability.AttrFCSkillName] = skillName
				spanAttrs[observability.AttrFCSkillMode] = "on_demand"
				// Langfuse-visible name override.
				spanAttrs[observability.AttrLangfuseObsName] = "skill.exec: " + skillName
			}
		}
	}
	// For load_skill, extract the skill name from args immediately.
	var skillNameForLoad string
	if t.name == "load_skill" {
		if nameArg, ok := input["name"].(string); ok && nameArg != "" {
			skillNameForLoad = nameArg
			spanName = "skill.load(" + nameArg + ")"
			spanAttrs[observability.AttrFCSkillName] = nameArg
			spanAttrs[observability.AttrLangfuseObsName] = "skill.load: " + nameArg
		}
	}

	argsJSON, marshalErr := json.Marshal(input)
	// Attach tool args only when capture is enabled; apply redaction to scrub secrets.
	if marshalErr == nil && t.cfg.Capture.ToolArgs {
		redacted := observability.RedactJSON(string(argsJSON), t.cfg.Redaction)
		spanAttrs[observability.AttrLangfuseObsInput] = truncateToolText(redacted, 2000)
	}

	ctx, span := tracer.StartChild(ctx, spanName, spanAttrs)

	// Convert input map to JSON for FastClaw's ToolFunc (reuse argsJSON).
	if marshalErr != nil {
		span.End(marshalErr)
		return &sdktypes.ToolResult{IsError: true, Error: marshalErr.Error()}, nil
	}

	result, err := t.registry.Execute(ctx, t.name, string(argsJSON))
	if err != nil {
		errText := result
		if errText != "" {
			errText += "\n"
		}
		errText += err.Error()
		errAttrs := map[string]any{observability.AttrFCToolIsError: true}
		if t.cfg.Capture.ToolResult {
			errAttrs[observability.AttrLangfuseObsOutput] = truncateToolText(
				observability.RedactJSON(errText, t.cfg.Redaction), 2000)
		}
		span.SetAttrs(errAttrs)
		span.End(err)
		return &sdktypes.ToolResult{
			IsError: true,
			Error:   errText,
			Content: []sdktypes.ContentBlock{{
				Type: sdktypes.ContentBlockText,
				Text: errText,
			}},
		}, nil
	}

	// Attach output to the span only when capture is enabled.
	if result != "" && t.cfg.Capture.ToolResult {
		span.SetAttrs(map[string]any{
			observability.AttrLangfuseObsOutput: truncateToolText(
				observability.RedactJSON(result, t.cfg.Redaction), 2000),
		})
	}

	// For load_skill, also emit a catalog event with bytes loaded.
	if skillNameForLoad != "" {
		tracer.RecordEvent(ctx, observability.SpanSkillLoad, map[string]any{
			observability.AttrFCSkillName:  skillNameForLoad,
			observability.AttrFCSkillMode:  "on_demand",
			observability.AttrFCSkillBytes: len(result),
		})
	}
	_ = skillNameForExec // detected via span name above

	span.End(nil)
	return &sdktypes.ToolResult{
		Content: []sdktypes.ContentBlock{{
			Type: sdktypes.ContentBlockText,
			Text: result,
		}},
	}, nil
}

// truncateToolText limits tool arg/result strings sent to Langfuse.
func truncateToolText(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes]) + "…[truncated]"
}

func (t *toolAdapter) IsConcurrencySafe(input map[string]interface{}) bool {
	return readOnlyTools[t.name]
}

func (t *toolAdapter) IsReadOnly(input map[string]interface{}) bool {
	return readOnlyTools[t.name]
}

// sdkEngine wraps SDK components for concurrent tool execution and cost tracking.
type sdkEngine struct {
	costTracker *costtracker.Tracker
}

// newSDKEngine creates a new SDK engine with cost tracking.
func newSDKEngine(sessionID string) *sdkEngine {
	return &sdkEngine{
		costTracker: costtracker.NewTracker(sessionID),
	}
}

// buildSDKRegistry converts FastClaw's tool registry into an SDK registry.
func buildSDKRegistry(fcRegistry *tools.Registry, tracer observability.RuntimeTracer, cfg observability.Config) *sdktools.Registry {
	sdkReg := sdktools.NewRegistry()
	for _, def := range fcRegistry.Definitions() {
		sdkReg.Register(&toolAdapter{
			name:        def.Function.Name,
			description: def.Function.Description,
			params:      def.Function.Parameters,
			registry:    fcRegistry,
			tracer:      tracer,
			cfg:         cfg,
		})
	}
	return sdkReg
}

// toolCallResult holds the result of a single tool call with metadata.
type toolCallResult struct {
	toolCallID string
	toolName   string
	result     string
	err        error
	errorKind  tools.ToolErrorKind
	terminal   bool
}

// executeToolsConcurrently runs tool calls using the SDK's concurrent executor.
func (e *sdkEngine) executeToolsConcurrently(ctx context.Context, fcRegistry *tools.Registry, toolCalls []provider.ToolCall, workingDir string, tracer observability.RuntimeTracer, cfg observability.Config) []toolCallResult {
	if tracer == nil {
		tracer = observability.NewNoopTracer()
	}
	sdkReg := buildSDKRegistry(fcRegistry, tracer, cfg)
	executor := sdktools.NewExecutor(sdkReg, nil, &sdktypes.ToolUseContext{
		WorkingDir: workingDir,
		AbortCtx:   ctx,
	})

	// Convert FastClaw tool calls to SDK format
	calls := make([]sdktools.ToolCallRequest, len(toolCalls))
	for i, tc := range toolCalls {
		var input map[string]interface{}
		if err := json.Unmarshal([]byte(tc.Function.Arguments), &input); err != nil {
			// Native parse failed. The provider layer already attempts a
			// repair when finish_reason=="length", but that signal can
			// be missing on providers that lie about their stop reason
			// (or where the cut happened for a non-length reason the
			// repair pass gated on). Try jsonrepair once more here as a
			// last line of defense before degrading to the _raw sentinel
			// — which otherwise hands the tool a `_raw` key it almost
			// certainly doesn't understand and silently fails on.
			if repaired, ok := provider.JSONRepairToolArgs(tc.Function.Arguments, true); ok {
				if err2 := json.Unmarshal([]byte(repaired), &input); err2 == nil {
					slog.Warn("sdkbridge repaired tool args after parse failure",
						"agent", "", "tool", tc.Function.Name,
						"tool_call_id", tc.ID)
				}
			}
			if input == nil {
				input = map[string]interface{}{"_raw": tc.Function.Arguments}
			}
		}
		calls[i] = sdktools.ToolCallRequest{
			ToolUseID: tc.ID,
			ToolName:  tc.Function.Name,
			Input:     input,
		}
	}

	start := time.Now()
	responses := executor.RunTools(ctx, calls)
	e.costTracker.AddToolDuration(time.Since(start))

	// Anthropic (and OpenAI) require a tool_result for every tool_use the
	// model just emitted — orphaned tool_use IDs make the next API call
	// return 400 invalid_request_error. The SDK can short-circuit and
	// return fewer responses than requested (context cancel, executor
	// poisoned by a sandbox-creation failure, etc.), so build the result
	// slice keyed on toolCalls and look up by ToolUseID instead of zipping
	// position-by-position. Missing entries become explicit failure
	// tool_results so the conversation history stays well-formed.
	byID := make(map[string]sdktools.ToolCallResponse, len(responses))
	for _, resp := range responses {
		byID[resp.ToolUseID] = resp
	}
	results := make([]toolCallResult, len(toolCalls))
	for i, tc := range toolCalls {
		resp, ok := byID[tc.ID]
		if !ok {
			results[i] = toolCallResult{
				toolCallID: tc.ID,
				toolName:   tc.Function.Name,
				result:     "tool execution did not return a result (sandbox or executor failure — check gateway logs)",
				err:        fmt.Errorf("no response from executor for tool_use %s", tc.ID),
			}
			continue
		}
		var resultText string
		if resp.Result != nil {
			if resp.Result.IsError {
				resultText = resp.Result.Error
				if resultText == "" && len(resp.Result.Content) > 0 {
					resultText = resp.Result.Content[0].Text
				}
				err := fmt.Errorf("%s", resultText)
				kind, terminal := tools.ClassifyToolErrorText(resultText)
				result := resultText
				if !terminal {
					result += "\n[Analyze the error above and try a different approach.]"
				}
				results[i] = toolCallResult{
					toolCallID: resp.ToolUseID,
					toolName:   toolCalls[i].Function.Name,
					result:     result,
					err:        err,
					errorKind:  kind,
					terminal:   terminal,
				}
				continue
			}
			// Extract text from content blocks
			var parts []string
			for _, cb := range resp.Result.Content {
				if cb.Text != "" {
					parts = append(parts, cb.Text)
				}
			}
			resultText = strings.Join(parts, "\n")
		}
		if resp.Error != nil {
			kind, terminal := tools.ClassifyToolError(resp.Error)
			results[i] = toolCallResult{
				toolCallID: resp.ToolUseID,
				toolName:   toolCalls[i].Function.Name,
				result:     resultText,
				err:        resp.Error,
				errorKind:  kind,
				terminal:   terminal,
			}
		} else {
			results[i] = toolCallResult{
				toolCallID: resp.ToolUseID,
				toolName:   toolCalls[i].Function.Name,
				result:     resultText,
			}
		}
	}
	return results
}
