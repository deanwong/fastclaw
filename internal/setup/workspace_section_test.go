package setup

import (
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/store"
	"github.com/fastclaw-ai/fastclaw/internal/workspace"
)

func TestWorkspaceSectionForScope(t *testing.T) {
	iso := store.ProjectWorkspaceModeIsolatedSessions
	shared := store.ProjectWorkspaceModeShared

	cases := []struct {
		name      string
		scopeKind string
		mode      string
		want      string
	}{
		{"isolated project root → shared section", string(workspace.ScopeKindProjectRoot), iso, workspaceSectionProjectShared},
		{"isolated project session → this session", string(workspace.ScopeKindProjectSession), iso, workspaceSectionSessionPrivate},
		{"loose session → this session", string(workspace.ScopeKindSession), iso, workspaceSectionSessionPrivate},
		{"shared project root → project workspace", string(workspace.ScopeKindProjectRoot), shared, workspaceSectionProjectWorkspace},
		{"shared project session → project workspace", string(workspace.ScopeKindProjectSession), shared, workspaceSectionProjectWorkspace},
		{"agent root → no section", string(workspace.ScopeKindAgentRoot), iso, ""},
		{"empty mode falls back to isolated semantics", string(workspace.ScopeKindProjectRoot), "", workspaceSectionProjectShared},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := workspaceSectionForScope(tc.scopeKind, tc.mode); got != tc.want {
				t.Errorf("workspaceSectionForScope(%q, %q) = %q, want %q", tc.scopeKind, tc.mode, got, tc.want)
			}
		})
	}
}
