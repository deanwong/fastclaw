package guardrail

import (
	"context"
	"testing"
)

func TestDangerousCommandRuleBlocksExec(t *testing.T) {
	engine := DefaultEngine()
	result, err := engine.Check(context.Background(), Request{
		ToolName: "exec",
		RawArgs:  []byte(`{"command":"rm -rf /"}`),
	})
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if result.Decision != DecisionDeny || result.RuleID != RuleDangerousCommand {
		t.Fatalf("result = %+v, want dangerous command deny", result)
	}
}

func TestDangerousCommandRuleAllowsWorkspaceRemove(t *testing.T) {
	engine := DefaultEngine()
	result, err := engine.Check(context.Background(), Request{
		ToolName: "exec",
		RawArgs:  []byte(`{"command":"rm -rf /workspace"}`),
	})
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if result.Decision != DecisionAllow {
		t.Fatalf("result = %+v, want allow", result)
	}
}

func TestDangerousCommandRuleBlocksRootRemoveWithSudo(t *testing.T) {
	engine := DefaultEngine()
	result, err := engine.Check(context.Background(), Request{
		ToolName: "host_exec",
		RawArgs:  []byte(`{"command":"sudo rm -fr /"}`),
	})
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if result.Decision != DecisionDeny || result.RuleID != RuleDangerousCommand {
		t.Fatalf("result = %+v, want dangerous command deny", result)
	}
}

func TestDangerousCommandRuleAllowsNonExec(t *testing.T) {
	engine := DefaultEngine()
	result, err := engine.Check(context.Background(), Request{
		ToolName: "write_file",
		RawArgs:  []byte(`{"path":"note.txt","content":"rm -rf /"}`),
	})
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if result.Decision != DecisionAllow {
		t.Fatalf("result = %+v, want allow", result)
	}
}
