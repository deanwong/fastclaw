package provider

import (
	"encoding/json"
	"log/slog"

	"github.com/kaptinlin/jsonrepair"
)

// JSONRepairToolArgs attempts to recover tool-call argument JSON that
// was truncated by an upstream max_tokens cut. It is intentionally a
// no-op unless the caller knows the message was truncated (passes
// truncated=true) AND the current Arguments string fails to parse —
// running the repair on syntactically-valid JSON would risk silently
// "fixing" a genuine model bug that should surface as an error.
//
// On a successful repair: Arguments is replaced in place and the
// repaired bool is true. On any failure (repair errored, repair still
// not valid JSON, repair returned identical input) the call is a
// no-op and repaired is false; the caller decides whether to surface
// an error or fall through to the existing _raw / failure paths.
//
// We log at debug level only — the agent loop is the right place to
// surface truncation to the operator (via metrics / structured warn),
// not the repair primitive itself.
func JSONRepairToolArgs(args string, truncated bool) (repaired string, ok bool) {
	if !truncated {
		return args, false
	}
	if args == "" {
		return args, false
	}
	if json.Valid([]byte(args)) {
		return args, false
	}
	fixed, err := jsonrepair.Repair(args)
	if err != nil {
		return args, false
	}
	if fixed == args {
		return args, false
	}
	if !json.Valid([]byte(fixed)) {
		return args, false
	}
	return fixed, true
}

// repairTruncatedToolCalls walks a tool_call slice and, when the
// finish reason marks the response as truncated, runs JSONRepairToolArgs
// over each call's Arguments. Repaired calls are mutated in place.
// Returns the count of calls that were actually repaired so callers
// can log / count.
//
// finishReason is the normalized provider stop reason ("length" means
// truncated). Any other value short-circuits the repair pass — keeping
// the policy "only repair when we know it was cut off" enforced at one
// site rather than scattered across providers.
func repairTruncatedToolCalls(calls []ToolCall, finishReason, providerTag, model string) int {
	if finishReason != "length" || len(calls) == 0 {
		return 0
	}
	n := 0
	for i := range calls {
		fixed, ok := JSONRepairToolArgs(calls[i].Function.Arguments, true)
		if !ok {
			continue
		}
		slog.Warn("tool_call_args_repaired_after_truncation",
			"provider", providerTag,
			"model", model,
			"tool", calls[i].Function.Name,
			"tool_call_id", calls[i].ID,
			"before_len", len(calls[i].Function.Arguments),
			"after_len", len(fixed),
		)
		calls[i].Function.Arguments = fixed
		calls[i].Function.Truncated = true
		n++
	}
	return n
}
