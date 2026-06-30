package guardrail

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

const (
	DecisionAllow = "allow"
	DecisionDeny  = "deny"
	DecisionWarn  = "warn"

	RuleDangerousCommand = "dangerous_command"
)

type Request struct {
	ToolName  string
	RawArgs   json.RawMessage
	UserID    string
	AgentID   string
	ProjectID string
	SessionID string
}

type Result struct {
	Decision string
	RuleID   string
	Reason   string
}

type Rule interface {
	Check(ctx context.Context, req Request) (Result, error)
}

type Engine struct {
	rules []Rule
}

func NewEngine(rules ...Rule) *Engine {
	return &Engine{rules: rules}
}

func DefaultEngine() *Engine {
	return NewEngine(DangerousCommandRule{})
}

func (e *Engine) Check(ctx context.Context, req Request) (Result, error) {
	if e == nil {
		return Result{Decision: DecisionAllow}, nil
	}
	for _, rule := range e.rules {
		result, err := rule.Check(ctx, req)
		if err != nil {
			return Result{}, err
		}
		switch result.Decision {
		case DecisionDeny, DecisionWarn:
			return result, nil
		}
	}
	return Result{Decision: DecisionAllow}, nil
}

type DangerousCommandRule struct{}

type execArgs struct {
	Command string `json:"command"`
}

var dangerousCommandPatterns = []string{
	"mkfs",
	"dd if=",
	":(){:|:&};:",
	"> /dev/sda",
}

func (DangerousCommandRule) Check(_ context.Context, req Request) (Result, error) {
	if req.ToolName != "exec" && req.ToolName != "host_exec" {
		return Result{Decision: DecisionAllow}, nil
	}
	var args execArgs
	if err := json.Unmarshal(req.RawArgs, &args); err != nil {
		return Result{Decision: DecisionAllow}, nil
	}
	lower := strings.ToLower(args.Command)
	if isDangerousRootRemove(lower) {
		return Result{
			Decision: DecisionDeny,
			RuleID:   RuleDangerousCommand,
			Reason:   fmt.Sprintf("dangerous command blocked: %s", args.Command),
		}, nil
	}
	for _, pattern := range dangerousCommandPatterns {
		if strings.Contains(lower, pattern) {
			return Result{
				Decision: DecisionDeny,
				RuleID:   RuleDangerousCommand,
				Reason:   fmt.Sprintf("dangerous command blocked: %s", args.Command),
			}, nil
		}
	}
	return Result{Decision: DecisionAllow}, nil
}

func isDangerousRootRemove(command string) bool {
	tokens := shellishTokens(command)
	for i, token := range tokens {
		if token != "rm" {
			continue
		}
		recursive := false
		for _, arg := range tokens[i+1:] {
			if arg == "--" {
				continue
			}
			if strings.HasPrefix(arg, "-") && arg != "-" {
				if strings.Contains(arg, "r") || strings.Contains(arg, "R") {
					recursive = true
				}
				continue
			}
			if recursive && isRootDeleteTarget(arg) {
				return true
			}
			break
		}
	}
	return false
}

func shellishTokens(command string) []string {
	fields := strings.FieldsFunc(command, func(r rune) bool {
		switch r {
		case ' ', '\t', '\n', '\r', ';', '&', '|', '(', ')':
			return true
		default:
			return false
		}
	})
	out := make([]string, 0, len(fields))
	for _, field := range fields {
		field = strings.Trim(field, `"'`)
		if field != "" {
			out = append(out, field)
		}
	}
	return out
}

func isRootDeleteTarget(target string) bool {
	target = strings.Trim(target, `"'`)
	switch target {
	case "/", "/*", "/.", "/..":
		return true
	default:
		return false
	}
}
