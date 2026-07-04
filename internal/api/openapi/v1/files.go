package v1

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/fastclaw-ai/fastclaw/internal/store"
)

var markdownAllowlist = map[string]bool{
	"SOUL.md": true, "IDENTITY.md": true, "AGENTS.md": true,
	"BOOTSTRAP.md": true, "TOOLS.md": true, "HEARTBEAT.md": true,
	"USER.md": true, "MEMORY.md": true,
}

var subjectMarkdown = map[string]bool{
	"USER.md":   true,
	"MEMORY.md": true,
}

func (s *Server) handleGetMarkdown(w http.ResponseWriter, r *http.Request) {
	target, ok := s.markdownTarget(w, r)
	if !ok {
		return
	}
	data, err := s.store.GetAgentFileExact(r.Context(), target.agentID, target.userID, target.name)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusOK, target.response("", "default"))
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error(), "server_error", "read_markdown_failed")
		return
	}
	writeJSON(w, http.StatusOK, target.response(string(data), "db"))
}

func (s *Server) handlePutMarkdown(w http.ResponseWriter, r *http.Request) {
	target, ok := s.markdownTarget(w, r)
	if !ok {
		return
	}
	var req struct {
		Content string `json:"content"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body", "invalid_request_error", "invalid_json")
		return
	}
	if err := s.store.SaveAgentFile(r.Context(), target.agentID, target.userID, target.name, []byte(req.Content)); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error(), "server_error", "write_markdown_failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"updated":  true,
		"agent_id": target.agentID,
		"name":     target.name,
		"scope":    target.scope,
	})
}

func (s *Server) handleDeleteMarkdown(w http.ResponseWriter, r *http.Request) {
	target, ok := s.markdownTarget(w, r)
	if !ok {
		return
	}
	if err := s.store.DeleteAgentFile(r.Context(), target.agentID, target.userID, target.name); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error(), "server_error", "delete_markdown_failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"deleted":  true,
		"agent_id": target.agentID,
		"name":     target.name,
		"scope":    target.scope,
	})
}

type markdownTargetInfo struct {
	agentID string
	name    string
	userID  string
	scope   string
}

func (m markdownTargetInfo) response(content, source string) map[string]any {
	return map[string]any{
		"agent_id": m.agentID,
		"name":     m.name,
		"scope":    m.scope,
		"content":  content,
		"source":   source,
	}
}

func (s *Server) markdownTarget(w http.ResponseWriter, r *http.Request) (markdownTargetInfo, bool) {
	if !s.requireStore(w) {
		return markdownTargetInfo{}, false
	}
	if _, ok := requireAdminKey(w, r); !ok {
		return markdownTargetInfo{}, false
	}
	agentID, name := r.PathValue("agent_id"), r.PathValue("name")
	if !markdownAllowlist[name] {
		writeError(w, http.StatusBadRequest, "filename not allowed", "invalid_request_error", "filename_not_allowed")
		return markdownTargetInfo{}, false
	}
	ag, ok := s.ensureAgentExists(w, r, agentID)
	if !ok {
		return markdownTargetInfo{}, false
	}
	if subjectMarkdown[name] {
		subj, ok := s.resolveSubject(w, r)
		if !ok {
			return markdownTargetInfo{}, false
		}
		return markdownTargetInfo{agentID: agentID, name: name, userID: subj.UserID, scope: "user"}, true
	}
	return markdownTargetInfo{agentID: agentID, name: name, userID: ag.UserID, scope: "agent"}, true
}

func (s *Server) handleListWorkspaceFiles(w http.ResponseWriter, r *http.Request) {
	if !s.requireStore(w) {
		return
	}
	if _, ok := requireAdminKey(w, r); !ok {
		return
	}
	if s.workspace == nil {
		writeError(w, http.StatusInternalServerError, "workspace store not configured", "server_error", "workspace_not_configured")
		return
	}
	subj, _ := subjectFromContext(r.Context())
	agentID := r.PathValue("agent_id")
	if _, ok := s.ensureAgentExists(w, r, agentID); !ok {
		return
	}
	sessionID := strings.TrimSpace(r.URL.Query().Get("session_id"))
	projectID := strings.TrimSpace(r.URL.Query().Get("project_id"))
	if sessionID == "" && projectID == "" {
		writeError(w, http.StatusBadRequest, "session_id or project_id is required", "invalid_request_error", "workspace_scope_required")
		return
	}
	if sessionID != "" {
		sess, err := s.store.GetSession(r.Context(), subj.UserID, agentID, sessionID)
		if err != nil {
			writeError(w, http.StatusNotFound, "session not found", "not_found_error", "session_not_found")
			return
		}
		if projectID != "" && sess.ProjectID != "" && projectID != sess.ProjectID {
			writeError(w, http.StatusBadRequest, "project_id does not match session", "invalid_request_error", "project_session_mismatch")
			return
		}
		if projectID == "" {
			projectID = sess.ProjectID
		}
	} else if projectID != "" {
		if _, err := s.store.GetProject(r.Context(), subj.UserID, agentID, projectID); err != nil {
			writeError(w, http.StatusNotFound, "project not found", "not_found_error", "project_not_found")
			return
		}
	}
	writeError(w, http.StatusNotImplemented, "workspace file listing requires a user-scoped workspace store", "invalid_request_error", "workspace_list_not_supported")
}
