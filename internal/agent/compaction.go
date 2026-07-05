package agent

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/provider"
)

const (
	// DefaultTokenThreshold is the default threshold at which compaction triggers (80K tokens).
	DefaultTokenThreshold = 80000
	// PruneTurnAge is the number of recent turns to keep intact; older messages get pruned.
	PruneTurnAge = 20
	// truncatedPlaceholder replaces pruned tool results.
	truncatedPlaceholder = "[Result truncated - see memory logs]"
)

// estimateOverheadTokens is a flat allowance (in tokens) added to the
// chars/4 estimate to account for the system prompt + tool definitions
// that EstimateTokens can't see (it only gets the conversation messages).
// Rough but bounded — only used on the first turn before the provider
// reports a real InputTokens count, after which contextUsedTokens prefers
// the accurate value.
const estimateOverheadTokens = 2000

// EstimateTokens provides a rough token estimate (chars/4) over a message
// list, plus a flat overhead for the system prompt + tool schemas the
// caller doesn't pass in. Counts every field that ships to the model:
// Content, multimodal ContentParts text, extended-thinking blocks, and
// tool-call name/arguments. Image parts are not counted (their token cost
// depends on resolution and can't be derived from the URL) — the real
// InputTokens from the provider covers that once the first response lands.
func EstimateTokens(messages []provider.Message) int {
	total := estimateOverheadTokens
	for _, m := range messages {
		total += len(m.Content) / 4
		total += len(m.Thinking) / 4
		for _, p := range m.ContentParts {
			if p.Type == "text" {
				total += len(p.Text) / 4
			}
		}
		for _, tc := range m.ToolCalls {
			total += len(tc.Function.Arguments) / 4
			total += len(tc.Function.Name) / 4
		}
	}
	return total
}

// CompactResult holds the result of a compaction operation.
type CompactResult struct {
	Messages []provider.Message
	Pruned   bool
	LogFile  string
}

// CompactMessages prunes and optionally compresses the message history when
// the context reaches the given threshold.
//
// usedTokens is the caller's best estimate of the CURRENT context size
// (provider-reported InputTokens when available, else a chars/4 estimate —
// see contextUsedTokens). threshold is the model-aware trigger point
// (ContextBudget.Threshold = window * ratio). Passing these in lets the
// decision be model-aware instead of pinned to a global 80K constant.
//
// Because usedTokens reflects the full context (system + tools + history)
// but the prune/compress steps only mutate the message list, we track
// reductions as estimate DELTAS applied to the real baseline rather than
// re-estimating absolute values (which would silently drop the system +
// tool-schema cost and under-count).
//
// Step 1 (Pruning): strip tool-result content from messages older than
// PruneTurnAge. Step 2 (Compression): if still over threshold, summarize
// older messages via the LLM. Full history is logged before any mutation.
//
// force=true skips the threshold gate and always prunes (used by an
// explicit /compact) — it still no-ops when there's nothing to prune.
func CompactMessages(messages []provider.Message, usedTokens, threshold int, workspace string, prov provider.Provider, model string, force bool) (*CompactResult, error) {
	if threshold <= 0 {
		threshold = DefaultTokenThreshold
	}
	if !force && usedTokens < threshold {
		return &CompactResult{Messages: messages}, nil
	}

	slog.Info("context compaction triggered", "used_tokens", usedTokens, "threshold", threshold, "message_count", len(messages), "force", force)

	// Write full history to log file before any modifications.
	logFile, err := writeHistoryLog(messages, workspace)
	if err != nil {
		slog.Warn("failed to write history log", "error", err)
	}

	// Baseline estimate over the untouched list; used only to measure the
	// delta each step removes, which we subtract from the real usedTokens.
	baseEst := EstimateTokens(messages)

	// Step 1: Pruning - strip tool results from older messages.
	pruned := pruneOldToolResults(messages)
	prunedUsed := usedTokens - (baseEst - EstimateTokens(pruned))

	slog.Info("after pruning", "used_before", usedTokens, "used_after", prunedUsed)

	if prunedUsed < threshold {
		return &CompactResult{
			Messages: pruned,
			Pruned:   true,
			LogFile:  logFile,
		}, nil
	}

	// Step 2: Compression - summarize older messages.
	prunedEst := EstimateTokens(pruned)
	compressed, err := compressOlderMessages(pruned, prov, model)
	if err != nil {
		slog.Warn("compression failed, using pruned messages", "error", err)
		return &CompactResult{
			Messages: pruned,
			Pruned:   true,
			LogFile:  logFile,
		}, nil
	}

	compressedUsed := prunedUsed - (prunedEst - EstimateTokens(compressed))
	slog.Info("after compression", "used_before", prunedUsed, "used_after", compressedUsed)

	return &CompactResult{
		Messages: compressed,
		Pruned:   true,
		LogFile:  logFile,
	}, nil
}

// safeCompactionCutoff advances cutoff forward past any leading tool
// messages so the recent tail never starts with a "tool" role. If we
// shipped a list of the form [summary_user, tool, ...] to the
// provider, OpenAI-compatible APIs would reject with:
//
//	"Messages with role 'tool' must be a response to a preceding
//	 message with 'tool_calls'"
//
// — the previous assistant.tool_calls that "tool" was answering got
// swallowed into the summary on its own side of cutoff. Anthropic
// won't 400 on this but the contract is the same: a tool reply
// without its parent call is semantic garbage.
//
// We only need to step past leading tool messages. If the tail begins
// with assistant(tool_calls), that's fine — its tool replies (if any)
// come AFTER it in the tail.
//
// Pure function; no allocation; safe with cutoff at any value.
func safeCompactionCutoff(messages []provider.Message, cutoff int) int {
	if cutoff < 0 {
		cutoff = 0
	}
	for cutoff < len(messages) && messages[cutoff].Role == "tool" {
		cutoff++
	}
	return cutoff
}

// pruneOldToolResults strips tool result content from messages older than PruneTurnAge.
func pruneOldToolResults(messages []provider.Message) []provider.Message {
	if len(messages) <= PruneTurnAge {
		return messages
	}

	cutoff := len(messages) - PruneTurnAge
	result := make([]provider.Message, len(messages))
	copy(result, messages)

	for i := 0; i < cutoff; i++ {
		if result[i].Role == "tool" && len(result[i].Content) > 200 {
			result[i] = provider.Message{
				Role:       "tool",
				Content:    truncatedPlaceholder,
				ToolCallID: result[i].ToolCallID,
				Name:       result[i].Name,
			}
		}
	}

	return result
}

// compressOlderMessages asks the LLM to summarize older messages into a compact summary.
func compressOlderMessages(messages []provider.Message, prov provider.Provider, model string) ([]provider.Message, error) {
	if len(messages) <= PruneTurnAge {
		return messages, nil
	}

	cutoff := safeCompactionCutoff(messages, len(messages)-PruneTurnAge)
	olderMessages := messages[:cutoff]

	// Build a text representation of older messages for summarization.
	// Skip runtime-injected messages (currently only goal_context
	// continuations): their content is synthetic audit scaffolding,
	// not conversation worth summarizing — and the latest one is
	// already preserved verbatim in the recent tail below, so the
	// model never loses the current audit context. This is the
	// pinned-head protection design §5.3 (b) calls for: old
	// goal_context messages are dropped entirely from the
	// compaction output; the live one rides through unchanged.
	var text string
	for _, m := range olderMessages {
		if m.Origin != provider.OriginUser {
			continue
		}
		text += fmt.Sprintf("[%s] %s\n", m.Role, m.Content)
	}

	summaryPrompt := []provider.Message{
		{
			Role:    "system",
			Content: "You are a conversation summarizer. Summarize the following conversation history into a compact summary that preserves key facts, decisions, and context. Be concise but don't lose important details.",
		},
		{
			Role:    "user",
			Content: fmt.Sprintf("Summarize this conversation:\n\n%s", text),
		},
	}

	resp, err := prov.Chat(nil, summaryPrompt, nil, model, 2048, 0.3)
	if err != nil {
		return nil, fmt.Errorf("summarize conversation: %w", err)
	}

	// Build new message list: summary + recent messages
	compressed := make([]provider.Message, 0, PruneTurnAge+1)
	compressed = append(compressed, provider.Message{
		Role:    "user",
		Content: fmt.Sprintf("[Conversation Summary]\n%s", resp.Content),
	})
	compressed = append(compressed, messages[cutoff:]...)

	return compressed, nil
}

// writeHistoryLog writes the full message history to a JSONL log file.
func writeHistoryLog(messages []provider.Message, workspace string) (string, error) {
	logDir := filepath.Join(workspace, "memory", "logs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		return "", fmt.Errorf("create log dir: %w", err)
	}

	timestamp := time.Now().Format("20060102_150405")
	logFile := filepath.Join(logDir, fmt.Sprintf("history_%s.jsonl", timestamp))

	f, err := os.Create(logFile)
	if err != nil {
		return "", fmt.Errorf("create log file: %w", err)
	}
	defer f.Close()

	enc := json.NewEncoder(f)
	for _, m := range messages {
		if err := enc.Encode(m); err != nil {
			return logFile, fmt.Errorf("encode message: %w", err)
		}
	}

	slog.Info("wrote history log", "file", logFile, "messages", len(messages))
	return logFile, nil
}
