package workspace

import (
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/store"
)

func TestResolveWorkspace(t *testing.T) {
	const (
		agent = "agt-1"
		proj  = "p-1"
		sess  = "s-abc"
	)
	iso := store.ProjectWorkspaceModeIsolatedSessions
	shared := store.ProjectWorkspaceModeShared

	cases := []struct {
		name      string
		project   string
		session   string
		mode      string
		wantView  ViewRef
		wantWrite ScopeRef
	}{
		{
			name:      "loose session",
			session:   sess,
			mode:      "",
			wantView:  ViewRef{Kind: ViewKindSession, AgentID: agent, SessionID: sess},
			wantWrite: ScopeRef{Kind: ScopeKindSession, AgentID: agent, SessionID: sess},
		},
		{
			name:      "project landing",
			project:   proj,
			mode:      iso,
			wantView:  ViewRef{Kind: ViewKindProjectTree, AgentID: agent, ProjectID: proj},
			wantWrite: ScopeRef{Kind: ScopeKindProjectRoot, AgentID: agent, ProjectID: proj},
		},
		{
			name:      "isolated project session: read spans, write private",
			project:   proj,
			session:   sess,
			mode:      iso,
			wantView:  ViewRef{Kind: ViewKindProjectTree, AgentID: agent, ProjectID: proj, SessionID: sess},
			wantWrite: ScopeRef{Kind: ScopeKindProjectSession, AgentID: agent, ProjectID: proj, SessionID: sess},
		},
		{
			name:      "shared project session collapses to root",
			project:   proj,
			session:   sess,
			mode:      shared,
			wantView:  ViewRef{Kind: ViewKindProjectTree, AgentID: agent, ProjectID: proj},
			wantWrite: ScopeRef{Kind: ScopeKindProjectRoot, AgentID: agent, ProjectID: proj},
		},
		{
			name:      "shared project landing == root",
			project:   proj,
			mode:      shared,
			wantView:  ViewRef{Kind: ViewKindProjectTree, AgentID: agent, ProjectID: proj},
			wantWrite: ScopeRef{Kind: ScopeKindProjectRoot, AgentID: agent, ProjectID: proj},
		},
		{
			name:      "empty mode defaults to isolated for project session",
			project:   proj,
			session:   sess,
			mode:      "",
			wantView:  ViewRef{Kind: ViewKindProjectTree, AgentID: agent, ProjectID: proj, SessionID: sess},
			wantWrite: ScopeRef{Kind: ScopeKindProjectSession, AgentID: agent, ProjectID: proj, SessionID: sess},
		},
		{
			name:      "agent aggregate",
			mode:      "",
			wantView:  ViewRef{Kind: ViewKindAgentTree, AgentID: agent},
			wantWrite: ScopeRef{Kind: ScopeKindAgentRoot, AgentID: agent},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ResolveWorkspace(agent, tc.project, tc.session, tc.mode)
			if got.View != tc.wantView {
				t.Errorf("View = %+v, want %+v", got.View, tc.wantView)
			}
			if got.WriteScope != tc.wantWrite {
				t.Errorf("WriteScope = %+v, want %+v", got.WriteScope, tc.wantWrite)
			}
		})
	}
}
