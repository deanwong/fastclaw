package workspace

import "github.com/fastclaw-ai/fastclaw/internal/store"

// WorkspaceResolution is the single source of truth for a workspace
// request. It answers exactly two questions and derives nothing
// redundant:
//
//   - View:       what to list / read from.
//   - WriteScope: where a relative write or upload lands.
//
// The per-file display section (Project shared / This session / Project
// workspace) is computed separately per listed file, since a single
// listing can span scopes; it is not carried here.
type WorkspaceResolution struct {
	View       ViewRef
	WriteScope ScopeRef
}

// ResolveWorkspace maps a request target (agent, project, session) plus
// the project's workspace mode to the read view and write scope. It is
// the one place that encodes the mode-specific rule:
//
//   - shared: a project session collapses onto the project root. Reads
//     and writes both ignore the per-session subspace, so every session
//     sees and edits the same files.
//   - isolated_sessions (default): a project session keeps its private
//     subspace for writes, while the read view spans project_root ∪ the
//     session's private files.
//
// mode is ignored for non-project targets (loose session, agent tree).
// An empty mode is treated as isolated_sessions.
func ResolveWorkspace(agentID, projectID, sessionID, mode string) WorkspaceResolution {
	switch {
	case projectID != "" && sessionID != "":
		if mode == store.ProjectWorkspaceModeShared {
			// Shared: session requests resolve to the project root for
			// both reads and writes. No per-session subspace.
			return WorkspaceResolution{
				View:       ViewRef{Kind: ViewKindProjectTree, AgentID: agentID, ProjectID: projectID},
				WriteScope: ScopeRef{Kind: ScopeKindProjectRoot, AgentID: agentID, ProjectID: projectID},
			}
		}
		// Isolated: read spans project_root ∪ session; writes land in
		// the session's private subspace.
		return WorkspaceResolution{
			View:       ViewRef{Kind: ViewKindProjectTree, AgentID: agentID, ProjectID: projectID, SessionID: sessionID},
			WriteScope: ScopeRef{Kind: ScopeKindProjectSession, AgentID: agentID, ProjectID: projectID, SessionID: sessionID},
		}
	case projectID != "":
		// Project landing (no session): project root in either mode.
		return WorkspaceResolution{
			View:       ViewRef{Kind: ViewKindProjectTree, AgentID: agentID, ProjectID: projectID},
			WriteScope: ScopeRef{Kind: ScopeKindProjectRoot, AgentID: agentID, ProjectID: projectID},
		}
	case sessionID != "":
		// Loose session, not in any project.
		return WorkspaceResolution{
			View:       ViewRef{Kind: ViewKindSession, AgentID: agentID, SessionID: sessionID},
			WriteScope: ScopeRef{Kind: ScopeKindSession, AgentID: agentID, SessionID: sessionID},
		}
	default:
		// Agent-wide aggregate.
		return WorkspaceResolution{
			View:       ViewRef{Kind: ViewKindAgentTree, AgentID: agentID},
			WriteScope: ScopeRef{Kind: ScopeKindAgentRoot, AgentID: agentID},
		}
	}
}
