package agent

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/logx"
	"github.com/fastclaw-ai/fastclaw/internal/provider"
	"github.com/fastclaw-ai/fastclaw/internal/session"
	"github.com/fastclaw-ai/fastclaw/internal/store"
)

func terminationForModelError(ctx context.Context, err error, fallbackContent string) (TurnTerminationReason, string, string) {
	return terminationForModelErrorWithImages(ctx, err, fallbackContent, nil)
}

// terminationForModelErrorWithImages is like terminationForModelError but also
// inspects the outgoing message slice: when the request carried image content
// and the provider returned a 400 error (even without the keyword patterns
// that isUnsupportedImageInputError looks for), we treat it as an image-input
// rejection and surface the user-facing guidance message instead of the
// generic fallback.
func terminationForModelErrorWithImages(ctx context.Context, err error, fallbackContent string, messages []provider.Message) (TurnTerminationReason, string, string) {
	if isTurnContextTimeout(ctx, err) {
		return TurnTerminationReasonContextTimeout, contextTimeoutTerminationContent(), contextTimeoutTerminationMessage()
	}
	if isTurnContextCanceled(ctx, err) {
		return TurnTerminationReasonUserCancelled, userCancelledTerminationContent(), userCancelledTerminationMessage()
	}
	if isUnsupportedImageInputError(err) {
		return TurnTerminationReasonLLMError, unsupportedImageInputTerminationContent(), err.Error()
	}
	// When images were in the request and the provider returned 400, it is
	// very likely the model does not support vision — even if the error body
	// didn't match any of our keyword patterns (providers vary widely).
	if messagesHaveImageContent(messages) {
		var apiErr *provider.APIError
		if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusBadRequest {
			return TurnTerminationReasonLLMError, unsupportedImageInputTerminationContent(), err.Error()
		}
	}
	return TurnTerminationReasonLLMError, fallbackContent, err.Error()
}

func terminationContentForStreamError(ctx context.Context, err error, partialContent, fallbackContent string) (TurnTerminationReason, string, string) {
	return terminationContentForStreamErrorWithImages(ctx, err, partialContent, fallbackContent, nil)
}

func terminationContentForStreamErrorWithImages(ctx context.Context, err error, partialContent, fallbackContent string, messages []provider.Message) (TurnTerminationReason, string, string) {
	reason, content, message := terminationForModelErrorWithImages(ctx, err, fallbackContent, messages)
	if strings.TrimSpace(partialContent) != "" {
		content = partialContent
	}
	return reason, content, message
}

// messagesHaveImageContent returns true when any user message in the slice
// contains an image_url content part. Used to broaden error classification
// when a provider rejects a request that included images.
func messagesHaveImageContent(messages []provider.Message) bool {
	for _, m := range messages {
		if m.Role != "user" {
			continue
		}
		for _, p := range m.ContentParts {
			if p.Type == "image_url" {
				return true
			}
		}
	}
	return false
}

func isTurnContextTimeout(ctx context.Context, err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	return errors.Is(context.Cause(ctx), context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded)
}

func isTurnContextCanceled(ctx context.Context, err error) bool {
	if errors.Is(err, context.Canceled) {
		return true
	}
	return errors.Is(context.Cause(ctx), context.Canceled) || errors.Is(ctx.Err(), context.Canceled)
}

func isUnsupportedImageInputError(err error) bool {
	if err == nil {
		return false
	}
	var apiErr *provider.APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusBadRequest {
		return false
	}
	msg := strings.ToLower(apiErr.Body + "\n" + err.Error())
	hasImageParam := strings.Contains(msg, "image_url") ||
		strings.Contains(msg, "image input") ||
		strings.Contains(msg, "vision") ||
		strings.Contains(msg, "multimodal") ||
		strings.Contains(msg, "multi-modal")
	if !hasImageParam {
		return false
	}
	for _, marker := range []string{
		"do not support",
		"does not support",
		"doesn't support",
		"not support",
		"not supported",
		"unsupported",
	} {
		if strings.Contains(msg, marker) {
			return true
		}
	}
	return false
}

func contextTimeoutTerminationContent() string {
	return "Server timeout."
}

func contextTimeoutTerminationMessage() string {
	return "The turn timed out before the agent finished."
}

func userCancelledTerminationContent() string {
	return "Turn stopped."
}

func userCancelledTerminationMessage() string {
	return "The turn was stopped by the user."
}

func userCancelledTerminationContentForTurn(ctx context.Context) (string, map[string]any) {
	content, truncated := turnOutputSnapshot(ctx)
	extra := map[string]any(nil)
	if truncated {
		extra = map[string]any{"partialOutputTruncated": true}
	}
	if strings.TrimSpace(content) != "" {
		return content, extra
	}
	return userCancelledTerminationContent(), extra
}

func unsupportedImageInputTerminationContent() string {
	return "The current model does not support image input. Please switch to a vision-capable model (e.g. GPT-4o, Claude 3.5 Sonnet, Gemini 1.5 Pro) in the model settings and try again."
}

func panicTerminationContent() string {
	return "Turn stopped due to an internal agent error."
}

func panicTerminationMessage(recovered any) string {
	return fmt.Sprintf("Recovered internal panic: %v", recovered)
}

func appendAndEmitTerminatedTurn(ctx context.Context, sess *session.Session, content string, reason TurnTerminationReason, terminationMessage string, extra map[string]any) provider.Message {
	meta := terminationMetadata(reason, terminationMessage, extra)
	msg := provider.Message{
		Role:      "assistant",
		Content:   content,
		Metadata:  meta,
		Timestamp: time.Now().UnixMilli(),
	}
	if !TryClaimTopLevelTurnTermination(ctx) {
		return msg
	}
	turnID := store.TurnIDFromContext(ctx)
	sessionKey := ""
	if sess != nil {
		sessionKey = sess.SessionKey()
	}
	logx.Info(ctx, "turn termination pipeline starting",
		"session", sessionKey,
		"reason", reason,
		"termination_message", terminationMessage,
		"content_len", len(content))
	if sess != nil {
		if turnID != "" {
			sess.AppendForTurn(turnID, msg)
			sess.MarkTerminal(turnID)
		} else {
			sess.Append(msg)
		}
	}
	_ = emitTurnEvent(ctx, TurnEvent{Type: "content", Data: map[string]any{
		"content":  content,
		"metadata": meta,
	}})
	emitTurnTerminated(ctx, reason, terminationMessage, extra)
	_ = emitTurnEvent(ctx, TurnEvent{Type: "done"})
	return msg
}

// iterationCapMetadata is the assistant-side metadata stamped on the
// forced final-delivery message so the UI can badge the bubble. Kept
// as a constructor so the key name stays canonical across the streaming
// and non-streaming paths.
func iterationCapMetadata(maxIterations int) map[string]any {
	return terminationMetadata(
		TurnTerminationReasonIterationCap,
		fmt.Sprintf("The turn stopped after reaching the %d tool-call limit.", maxIterations),
		map[string]any{
			"iterationCapReached": true,
			"iterationCapValue":   maxIterations,
		},
	)
}
