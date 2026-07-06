package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/fastclaw-ai/fastclaw/internal/logx"
	"github.com/fastclaw-ai/fastclaw/internal/provider"
	"github.com/fastclaw-ai/fastclaw/internal/session"
	"github.com/fastclaw-ai/fastclaw/internal/store"
	"github.com/fastclaw-ai/fastclaw/internal/workspace"
)

// ErrSharedProjectMoveUnsupported is returned by MoveWebChatSession when
// the move would cross a shared-workspace project boundary — i.e. the
// source OR the destination project is in "shared" mode.
//
// Rationale: a shared project has no per-session subspace; a session's
// files are merged into the project root (projects/<pid>/) and lose their
// session identity. Once merged, there is no record of which root file
// belonged to which session, so moving a session back OUT (or between
// shared projects) cannot faithfully reconstruct its private files — the
// old workspace-move path silently no-op'd and the files appeared to
// vanish. Rather than corrupt/orphan files, we refuse the move outright.
// The sidebar already blocks these drags in the UI; this is the
// server-side backstop for direct API calls.
var ErrSharedProjectMoveUnsupported = errors.New("moving a chat into or out of a shared-workspace project is not supported")

// WebChatHistory returns chat history for a specific session — the
// name is historical; it now serves any channel because the dashboard
// surfaces all-channel chats in the sidebar.
//
// Reads from the append-only session_messages archive (via
// Session.ArchivedMessages) instead of the in-memory working set, so
// post-compaction sessions show the original conversation rather than a
// summary + last 20 turns. Falls back to the working set when no
// archive is available (file-backed mode or pre-archive sessions).
//
// sessionId may be either a canonical session_key (what
// ListWebSessions returns) or a legacy web chat_id from older URLs;
// ResolveSessionKey untangles them.
func (a *Agent) WebChatHistory(sessionId string) []map[string]any {
	if sessionId == "" {
		sessionId = "web-ui"
	}
	resolved := a.sessions.ResolveSessionKey(sessionId)
	sess := a.sessions.GetByKey(resolved)
	loadErr := sess.LoadError()
	msgs := sess.ArchivedMessages()
	var history []map[string]any
	for _, m := range msgs {
		if m.Origin == provider.OriginSessionReset {
			entry := map[string]any{"role": "reset"}
			if m.Timestamp > 0 {
				entry["timestamp"] = m.Timestamp
			}
			history = append(history, entry)
			continue
		}
		// Hide runtime-injected messages (currently only goal_context
		// continuations). They live in the session for the LLM's
		// benefit; surfacing them to the user would expose audit
		// scaffolding the user never typed. Matches Codex's slash-only
		// /goal UX — the audit prompt is internal-only.
		if m.Origin != provider.OriginUser {
			continue
		}
		switch m.Role {
		case "user":
			// Multimodal user turns store text inside ContentParts and
			// leave Content empty (see HandleMessageStream's image
			// attachment path). Surface both shapes here:
			//   - text (Content fallback to joined text parts)
			//   - imageUrls (image_url parts) so the chat UI can render
			//     image thumbnails on bubbles loaded from history, not
			//     just on the live in-flight bubble.
			text := m.TextContent()
			var imageURLs []string
			for _, p := range m.ContentParts {
				if p.Type == "image_url" && p.ImageURL != nil && p.ImageURL.URL != "" {
					imageURLs = append(imageURLs, p.ImageURL.URL)
				}
			}
			attachments := attachedFilesFromMessage(m)
			// IM-routed turns store an "\[idoubi\]: hello" prefix on
			// Content so the LLM can attribute the line in group chats
			// when the system prompt rolls off. The web panel renders
			// the nickname separately from `senderName` metadata, so
			// strip the prefix from `text` here to keep the bubble body
			// clean. Cover both the escaped (post-fix) and unescaped
			// (legacy session rows) shapes.
			senderName, _ := m.Metadata["senderName"].(string)
			if senderName != "" {
				text = stripSenderPrefix(text, senderName)
			}
			if text == "" && len(imageURLs) == 0 && len(attachments) == 0 {
				continue
			}
			entry := map[string]any{"role": "user", "content": text}
			if m.Timestamp > 0 {
				entry["timestamp"] = m.Timestamp
			}
			if len(imageURLs) > 0 {
				entry["imageUrls"] = imageURLs
			}
			if len(attachments) > 0 {
				entry["attachments"] = attachments
			}
			if senderName != "" {
				entry["senderName"] = senderName
				if v, ok := m.Metadata["senderAvatarUrl"].(string); ok && v != "" {
					entry["senderAvatarUrl"] = v
				}
				if v, ok := m.Metadata["senderId"].(string); ok && v != "" {
					entry["senderId"] = v
				}
				if v, ok := m.Metadata["senderChannel"].(string); ok && v != "" {
					entry["senderChannel"] = v
				}
			}
			history = append(history, entry)
		case "assistant":
			entry := map[string]any{"role": "assistant"}
			if m.Timestamp > 0 {
				entry["timestamp"] = m.Timestamp
			}
			if m.Content != "" {
				entry["content"] = m.Content
			}
			if len(m.ToolCalls) > 0 {
				var calls []map[string]string
				for _, tc := range m.ToolCalls {
					calls = append(calls, map[string]string{
						"id":        tc.ID,
						"name":      tc.Function.Name,
						"arguments": tc.Function.Arguments,
					})
				}
				entry["toolCalls"] = calls
			}
			// Surface persisted assistant-side metadata so the UI can
			// re-render iteration-cap badges, etc. on history reload —
			// without this, the badge only ever showed on the live turn.
			if len(m.Metadata) > 0 {
				entry["metadata"] = m.Metadata
			}
			// Skip empty assistant messages (no content, no tool calls)
			if m.Content == "" && len(m.ToolCalls) == 0 {
				continue
			}
			history = append(history, entry)
		case "tool":
			entry := map[string]any{
				"role":       "tool",
				"content":    m.Content,
				"name":       m.Name,
				"toolCallId": m.ToolCallID,
			}
			if len(m.Metadata) > 0 {
				entry["metadata"] = m.Metadata
			}
			history = append(history, entry)
		}
	}
	if loadErr != nil {
		errEntry := map[string]any{
			"role":    "assistant",
			"content": "session archive restore failed: " + loadErr.Error(),
		}
		if len(history) == 0 {
			return []map[string]any{errEntry}
		}
		history = append(history, errEntry)
	}
	return history
}

// WebChatContextBudget returns the current context-window budget for a web
// session so a page reload can seed the context meter without waiting for the
// next turn's live context_status event (which is not persisted/replayed).
// Uses the session's cached provider-reported input tokens when present, else
// a chars/4 estimate over the working set. Returns the zero budget with a
// valid Window when the session is empty.
func (a *Agent) WebChatContextBudget(sessionId string) ContextBudget {
	if sessionId == "" {
		sessionId = "web-ui"
	}
	resolved := a.sessions.ResolveSessionKey(sessionId)
	sess := a.sessions.GetByKey(resolved)
	// Prefer the in-memory working set (drives the accurate LastInputTokens
	// path inside budgetForSession). But after a process restart the session
	// may not have been activated yet, leaving the working set empty — fall
	// back to the archived history so the chars/4 estimate still reflects the
	// real conversation size instead of reporting ~0%.
	msgs := sess.GetMessages()
	if len(msgs) == 0 {
		msgs = sess.ArchivedMessages()
	}
	return a.budgetForSession(sess, msgs)
}

// WebChatSessions returns a list of web chat sessions with metadata.
func (a *Agent) WebChatSessions() []session.WebSession {
	return a.sessions.ListWebSessions()
}

// DeleteWebChatSession removes a chat session (any channel) by the URL
// token — accepts either session_key or legacy web chat_id.
func (a *Agent) DeleteWebChatSession(sessionId string) error {
	return a.sessions.DeleteSessionByID(sessionId)
}

// RenameWebChatSession sets a custom title for a chat session (any
// channel) by the URL token.
func (a *Agent) RenameWebChatSession(sessionId, title string) error {
	return a.sessions.RenameSessionByID(sessionId, title)
}

// MoveWebChatSession reassigns a chat to a different project (or
// detaches it when projectID is "") and migrates its workspace files
// from the old scope to the new one. Drives the sidebar drag-and-drop
// affordance.
//
// Order matters:
//  1. Resolve the URL token to the canonical session_key.
//  2. Read the current project_id so we know the source workspace
//     scope (loose chat = sessions/<sid>/, project chat =
//     projects/<oldPid>/<sid>/).
//  3. Release any live sandbox bound to this chat — leaving it up
//     would keep the old bind-mount referenced and the new mount
//     wouldn't take effect until eviction. Released proactively so
//     the next turn cold-starts at the new path.
//  4. Move workspace files (no-op when the source dir is empty).
//  5. Flip sessions.project_id in the store and drop the in-memory
//     Session cache so the next Get re-reads the row.
//
// Steps 4 and 5 are not atomic: a crash between them leaves the row
// pointing at the new project but files at the old path (or vice
// versa). The pending follow-up move is idempotent — re-running this
// method finishes the migration cleanly.
func (a *Agent) MoveWebChatSession(ctx context.Context, sessionId, projectID string) error {
	key := a.sessions.ResolveSessionKey(sessionId)
	if key == "" {
		return fmt.Errorf("session not found: %s", sessionId)
	}
	oldProject := a.sessions.LookupSessionProject(key)
	if oldProject == projectID {
		return nil
	}
	// Refuse any move that touches a shared-workspace project — the
	// merge-into-root layout makes moving a session back out lossy. See
	// ErrSharedProjectMoveUnsupported. Checked before releasing the
	// sandbox or moving files so a rejected move has zero side effects.
	if a.projectWorkspaceMode(ctx, oldProject) == store.ProjectWorkspaceModeShared ||
		a.projectWorkspaceMode(ctx, projectID) == store.ProjectWorkspaceModeShared {
		return ErrSharedProjectMoveUnsupported
	}
	if a.sandboxPool != nil {
		if err := a.sandboxPool.Release(a.name, oldProject, key); err != nil {
			logx.Warn(ctx, "MoveWebChatSession: sandbox release failed",
				"agent", a.name, "session", key, "error", err)
		}
	}
	if a.workspaceStore != nil {
		if err := a.moveSessionWorkspace(ctx, oldProject, projectID, key); err != nil {
			return fmt.Errorf("workspace move: %w", err)
		}
	}
	return a.sessions.MoveSessionByID(sessionId, projectID)
}

// moveSessionWorkspace relocates a chat's files when it's dragged in or
// out of a project. The destination scope is mode-aware:
//
//   - shared target project: the project has no per-session subspace, so
//     the session's files merge into the project root
//     (moveSessionFilesToScope). A dir-rename can't be used because the
//     root is shared with other sessions and Store.Move refuses a
//     non-empty destination.
//   - isolated target (or loose detach): keep the session's private
//     subspace — a whole-dir rename via Store.Move
//     (projects/<pid>/<sid>/ or sessions/<sid>/).
//
// Without the shared branch a session moved into a shared project would
// land in projects/<pid>/<sid>/ with a session marker, which
// listProjectRoot hides — so the shared project's file panel would show
// nothing (the files exist but under a phantom session dir).
func (a *Agent) moveSessionWorkspace(ctx context.Context, oldProject, newProject, sessionKey string) error {
	if a.projectWorkspaceMode(ctx, newProject) == store.ProjectWorkspaceModeShared {
		return a.moveSessionFilesToScope(ctx, oldProject, sessionKey, newProject, "")
	}
	return a.workspaceStore.Move(ctx, a.name, oldProject, sessionKey, newProject, sessionKey)
}

// moveSessionFilesToScope copies a session's *private* files from its
// source scope into the destination (project root) scope one file at a
// time, then deletes the moved source files. Used for the shared-project
// merge where a whole-dir rename isn't possible (the root is shared with
// other sessions). Existing destination files with the same name are
// overwritten — the shared project root is intentionally a single merged
// namespace.
//
// Store.List merges project-root files (bare paths) with the session's
// private files (prefixed <sessionKey>/) when fromProject is set, so we
// keep only the private ones; a loose source (fromProject == "") has no
// root files and every path is already scope-relative.
func (a *Agent) moveSessionFilesToScope(ctx context.Context, fromProject, sessionKey, toProject, toSession string) error {
	files, err := a.workspaceStore.List(ctx, a.name, fromProject, sessionKey)
	if err != nil {
		return err
	}
	type moved struct{ storePath, logical string }
	var toMove []moved
	for _, f := range files {
		logical, ok := sessionPrivateLogicalPath(fromProject, sessionKey, f.Path)
		if !ok {
			continue
		}
		rc, err := a.workspaceStore.Get(ctx, a.name, fromProject, sessionKey, f.Path)
		if err != nil {
			return fmt.Errorf("read %s: %w", f.Path, err)
		}
		data, readErr := io.ReadAll(rc)
		rc.Close()
		if readErr != nil {
			return fmt.Errorf("read %s: %w", f.Path, readErr)
		}
		if err := a.workspaceStore.Put(ctx, a.name, toProject, toSession, logical, bytes.NewReader(data), int64(len(data)), f.ContentType); err != nil {
			return fmt.Errorf("write %s: %w", logical, err)
		}
		toMove = append(toMove, moved{storePath: f.Path, logical: logical})
	}
	// Drop the now-copied source files (leaves the empty subspace + marker
	// to be pruned by the store's own delete path).
	for _, m := range toMove {
		if err := a.workspaceStore.Delete(ctx, a.name, fromProject, sessionKey, m.storePath); err != nil && !errors.Is(err, workspace.ErrNotFound) {
			logx.Warn(ctx, "moveSessionFilesToScope: source cleanup failed",
				"agent", a.name, "session", sessionKey, "path", m.storePath, "error", err)
		}
	}
	return nil
}

// sessionPrivateLogicalPath extracts the scope-relative path of a
// session-private file from a Store.List result, or reports false when
// the path is a project-root file that belongs to the source project
// (not this session) and must not be moved.
//
//   - loose source (fromProject == ""): every listed path is already the
//     session's own file, scope-relative.
//   - project source: private files come back prefixed with
//     <sessionKey>/; root files come back bare and are skipped.
func sessionPrivateLogicalPath(fromProject, sessionKey, storePath string) (string, bool) {
	if fromProject == "" {
		return storePath, storePath != ""
	}
	prefix := sessionKey + "/"
	if rest, ok := strings.CutPrefix(storePath, prefix); ok && rest != "" {
		return rest, true
	}
	return "", false
}
