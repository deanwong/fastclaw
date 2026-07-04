package sandbox

import (
	"context"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/store"
	workspace2 "github.com/fastclaw-ai/fastclaw/internal/workspace"
)

func TestPoolViewRefModeAware(t *testing.T) {
	const (
		agent = "agt-1"
		proj  = "p-1"
		sess  = "s-abc"
	)
	cases := []struct {
		name      string
		mode      string
		projectID string
		sessionID string
		want      workspace2.ViewRef
	}{
		{
			name:      "isolated project session keeps its private subspace",
			mode:      store.ProjectWorkspaceModeIsolatedSessions,
			projectID: proj,
			sessionID: sess,
			want:      workspace2.ViewRef{Kind: workspace2.ViewKindProjectTree, AgentID: agent, ProjectID: proj, SessionID: sess},
		},
		{
			name:      "empty mode defaults to isolated for project session",
			mode:      "",
			projectID: proj,
			sessionID: sess,
			want:      workspace2.ViewRef{Kind: workspace2.ViewKindProjectTree, AgentID: agent, ProjectID: proj, SessionID: sess},
		},
		{
			name:      "shared project session collapses onto project root",
			mode:      store.ProjectWorkspaceModeShared,
			projectID: proj,
			sessionID: sess,
			want:      workspace2.ViewRef{Kind: workspace2.ViewKindProjectTree, AgentID: agent, ProjectID: proj},
		},
		{
			name:      "loose session unaffected by mode",
			mode:      store.ProjectWorkspaceModeShared,
			sessionID: sess,
			want:      workspace2.ViewRef{Kind: workspace2.ViewKindSession, AgentID: agent, SessionID: sess},
		},
		{
			name: "agent aggregate",
			mode: "",
			want: workspace2.ViewRef{Kind: workspace2.ViewKindAgentTree, AgentID: agent},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := WithProjectWorkspaceMode(context.Background(), tc.mode)
			got := poolViewRef(ctx, agent, tc.projectID, tc.sessionID)
			if got != tc.want {
				t.Errorf("poolViewRef = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestProjectWorkspaceModeContextRoundTrip(t *testing.T) {
	if got := ProjectWorkspaceModeFromContext(context.Background()); got != "" {
		t.Errorf("unset mode = %q, want empty", got)
	}
	ctx := WithProjectWorkspaceMode(context.Background(), store.ProjectWorkspaceModeShared)
	if got := ProjectWorkspaceModeFromContext(ctx); got != store.ProjectWorkspaceModeShared {
		t.Errorf("mode = %q, want %q", got, store.ProjectWorkspaceModeShared)
	}
	// Empty mode is a no-op wrap so the fallback stays isolated.
	if got := ProjectWorkspaceModeFromContext(WithProjectWorkspaceMode(context.Background(), "")); got != "" {
		t.Errorf("empty wrap = %q, want empty", got)
	}
}
