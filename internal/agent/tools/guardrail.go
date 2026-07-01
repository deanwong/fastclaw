package tools

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/fastclaw-ai/fastclaw/internal/guardrail"
)

func (r *Registry) checkGuardrail(ctx context.Context, name, args string) error {
	if r.guardrailEngine == nil {
		return nil
	}
	ts := r.turnState(ctx)
	req := guardrail.Request{
		ToolName: name,
		RawArgs:  json.RawMessage(args),
	}
	if ts != nil {
		req.UserID = ts.ChatterUserID
		req.AgentID = ts.AgentID
		req.ProjectID = ts.ProjectID
		req.SessionID = ts.SessionID
	}
	decision, err := r.guardrailEngine.Check(ctx, req)
	if err != nil {
		return fmt.Errorf("guardrail check: %w", err)
	}
	if decision.Decision == guardrail.DecisionDeny {
		return TerminalToolError(ToolErrorPolicyDenied, fmt.Errorf("%s", decision.Reason))
	}
	return nil
}
