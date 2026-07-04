package v1

import (
	"encoding/json"
	"errors"
	"net/http"
	"path"
	"sort"
	"strings"

	"github.com/fastclaw-ai/fastclaw/internal/store"
	"github.com/fastclaw-ai/fastclaw/internal/workspace"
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

type workspaceFileResponse struct {
	Path        string `json:"path"`
	Name        string `json:"name"`
	Type        string `json:"type"`
	Size        int64  `json:"size,omitempty"`
	ContentType string `json:"content_type,omitempty"`
	UpdatedAt   int64  `json:"updated_at,omitempty"`
	HasChildren bool   `json:"has_children,omitempty"`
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
	if _, ok := s.requireSubjectAgentReadable(w, r, subj, agentID); !ok {
		return
	}
	sessionID := strings.TrimSpace(r.URL.Query().Get("session_id"))
	projectID := strings.TrimSpace(r.URL.Query().Get("project_id"))
	scope := strings.TrimSpace(r.URL.Query().Get("scope"))
	if sessionID == "" && projectID == "" {
		writeError(w, http.StatusBadRequest, "session_id or project_id is required", "invalid_request_error", "workspace_scope_required")
		return
	}
	switch scope {
	case "":
		if sessionID != "" {
			scope = "session"
		} else {
			scope = "project"
		}
	case "session", "project":
	default:
		writeError(w, http.StatusBadRequest, "scope must be session or project", "invalid_request_error", "invalid_workspace_scope")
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
	if scope == "session" && sessionID == "" {
		writeError(w, http.StatusBadRequest, "session_id is required for session scope", "invalid_request_error", "session_scope_required")
		return
	}
	if scope == "project" && projectID == "" {
		writeError(w, http.StatusBadRequest, "project_id is required for project scope", "invalid_request_error", "project_scope_required")
		return
	}
	listProjectID, listSessionID := projectID, sessionID
	if scope == "project" {
		listSessionID = ""
	}
	parent, ok := cleanWorkspaceParent(w, r.URL.Query().Get("parent"))
	if !ok {
		return
	}
	files, err := s.workspace.List(r.Context(), agentID, listProjectID, listSessionID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error(), "server_error", "workspace_list_failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"agent_id":    agentID,
		"project_id":  listProjectID,
		"session_id":  listSessionID,
		"scope":       scope,
		"parent":      parent,
		"items":       workspaceLayer(files, parent),
		"lazy_loaded": true,
	})
}

func cleanWorkspaceParent(w http.ResponseWriter, raw string) (string, bool) {
	parent := strings.TrimSpace(raw)
	parent = strings.Trim(parent, "/")
	if parent == "" {
		return "", true
	}
	cleaned := path.Clean(parent)
	if cleaned == "." {
		return "", true
	}
	if strings.HasPrefix(cleaned, "../") || cleaned == ".." || path.IsAbs(cleaned) {
		writeError(w, http.StatusBadRequest, "invalid parent path", "invalid_request_error", "invalid_parent")
		return "", false
	}
	return cleaned, true
}

func workspaceLayer(files []workspace.ObjectInfo, parent string) []workspaceFileResponse {
	prefix := ""
	if parent != "" {
		prefix = parent + "/"
	}
	type dirEntry struct {
		path        string
		name        string
		hasChildren bool
	}
	dirs := map[string]*dirEntry{}
	out := make([]workspaceFileResponse, 0)
	for _, file := range files {
		p := strings.Trim(path.Clean(strings.Trim(file.Path, "/")), "/")
		if p == "" || (prefix != "" && !strings.HasPrefix(p, prefix)) {
			continue
		}
		rest := strings.TrimPrefix(p, prefix)
		if rest == "" {
			continue
		}
		name, child, hasChild := strings.Cut(rest, "/")
		if hasChild {
			dirPath := path.Join(parent, name)
			dir := dirs[dirPath]
			if dir == nil {
				dir = &dirEntry{path: dirPath, name: name}
				dirs[dirPath] = dir
			}
			dir.hasChildren = dir.hasChildren || child != ""
			continue
		}
		out = append(out, workspaceFileResponse{
			Path:        p,
			Name:        name,
			Type:        "file",
			Size:        file.Size,
			ContentType: file.ContentType,
			UpdatedAt:   unixTime(file.ModTime),
		})
	}
	for _, dir := range dirs {
		out = append(out, workspaceFileResponse{
			Path:        dir.path,
			Name:        dir.name,
			Type:        "directory",
			HasChildren: dir.hasChildren,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Type != out[j].Type {
			return out[i].Type == "directory"
		}
		return out[i].Name < out[j].Name
	})
	return out
}
