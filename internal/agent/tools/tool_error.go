package tools

import (
	"errors"
	"strings"

	"github.com/fastclaw-ai/fastclaw/internal/workspace"
)

type ToolErrorKind string

const (
	ToolErrorRetryable     ToolErrorKind = "retryable"
	ToolErrorUserAction    ToolErrorKind = "user_action_required"
	ToolErrorPolicyDenied  ToolErrorKind = "policy_denied"
	ToolErrorUnsupported   ToolErrorKind = "unsupported"
	ToolErrorQuotaExceeded ToolErrorKind = "quota_exceeded"
)

type ToolError struct {
	Kind     ToolErrorKind
	Terminal bool
	Err      error
}

func (e *ToolError) Error() string {
	if e == nil || e.Err == nil {
		return ""
	}
	return e.Err.Error()
}

func (e *ToolError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

func NewToolError(kind ToolErrorKind, terminal bool, err error) error {
	if err == nil {
		return nil
	}
	var existing *ToolError
	if errors.As(err, &existing) {
		return err
	}
	return &ToolError{Kind: kind, Terminal: terminal, Err: err}
}

func TerminalToolError(kind ToolErrorKind, err error) error {
	return NewToolError(kind, true, err)
}

func ClassifyToolError(err error) (ToolErrorKind, bool) {
	if err == nil {
		return "", false
	}
	var te *ToolError
	if errors.As(err, &te) {
		return te.Kind, te.Terminal
	}
	if errors.Is(err, workspace.ErrQuotaExceeded) {
		return ToolErrorQuotaExceeded, true
	}
	return ToolErrorRetryable, false
}

func ClassifyToolErrorText(text string) (ToolErrorKind, bool) {
	lower := strings.ToLower(text)
	switch {
	case strings.Contains(lower, "workspace: quota exceeded"),
		strings.Contains(lower, "workspace quota exceeded"),
		strings.Contains(lower, "workspace quota status unavailable"),
		strings.Contains(lower, "run_in_background is disabled while workspace quota block mode is enabled"):
		return ToolErrorQuotaExceeded, true
	case strings.Contains(lower, "dangerous command blocked"),
		strings.Contains(lower, "policy: "),
		strings.Contains(lower, "guardrail"):
		return ToolErrorPolicyDenied, true
	case strings.Contains(lower, "unknown tool:"):
		return ToolErrorUnsupported, false
	case strings.Contains(lower, "unsupported"):
		return ToolErrorUnsupported, true
	default:
		return ToolErrorRetryable, false
	}
}

func IsTerminalToolError(err error) bool {
	_, terminal := ClassifyToolError(err)
	return terminal
}
