package sandbox

import (
	"context"
	"path/filepath"
)

type disabledSkillsContextKey struct{}

// WithDisabledSkills attaches the current turn's disabled skill names to ctx
// so sandbox backends can avoid mounting or hydrating those skill folders.
func WithDisabledSkills(ctx context.Context, disabled map[string]bool) context.Context {
	if len(disabled) == 0 {
		return ctx
	}
	out := make(map[string]bool, len(disabled))
	for name, v := range disabled {
		if name != "" && v {
			out[name] = true
		}
	}
	if len(out) == 0 {
		return ctx
	}
	return context.WithValue(ctx, disabledSkillsContextKey{}, out)
}

func disabledSkillsFromContext(ctx context.Context) map[string]bool {
	if ctx == nil {
		return nil
	}
	disabled, _ := ctx.Value(disabledSkillsContextKey{}).(map[string]bool)
	return disabled
}

func skillDisabled(ctx context.Context, name string) bool {
	return disabledSkillsFromContext(ctx)[name]
}

func cloneDisabledSkills(disabled map[string]bool) map[string]bool {
	if len(disabled) == 0 {
		return nil
	}
	out := make(map[string]bool, len(disabled))
	for name, v := range disabled {
		if name != "" && v {
			out[name] = true
		}
	}
	return out
}

// skillDirsForAgent returns the host paths whose `<dir>/<skill-name>/`
// children should be mounted or hydrated at /skills/<skill-name> inside a
// sandbox. Per-agent dir comes first so its skills override same-named
// global ones, matching SkillsLoader precedence.
//
// home is the resolved FASTCLAW_HOME (or equivalent runtime root), not the
// process env — keeps tests / multi-instance debug honest.
func skillDirsForAgent(home, agentID string) []string {
	if home == "" {
		return nil
	}
	return []string{
		filepath.Join(home, "agents", agentID, "agent", "skills"),
		filepath.Join(home, "skills"),
	}
}
