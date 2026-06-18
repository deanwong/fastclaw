package sandbox

import (
	"context"
	"testing"
)

func TestDisabledSkillsContext(t *testing.T) {
	ctx := WithDisabledSkills(context.Background(), map[string]bool{
		"camoufox-cli": true,
		"enabled":      false,
	})

	if !skillDisabled(ctx, "camoufox-cli") {
		t.Fatal("camoufox-cli should be disabled")
	}
	if skillDisabled(ctx, "enabled") {
		t.Fatal("false entry should not disable skill")
	}
	if skillDisabled(context.Background(), "camoufox-cli") {
		t.Fatal("empty context should not disable skill")
	}
}
