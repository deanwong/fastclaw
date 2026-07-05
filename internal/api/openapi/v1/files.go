package v1

import (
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
			writeJSON(w, http.StatusOK, target.response(""))
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error(), "server_error", "read_markdown_failed")
		return
	}
	writeJSON(w, http.StatusOK, target.response(string(data)))
}

func (s *Server) handlePutMarkdown(w http.ResponseWriter, r *http.Request) {
	b := bindRequest(r)
	target, ok := s.markdownTarget(w, r)
	if !ok {
		return
	}
	var req struct {
		Content string `json:"content"`
	}
	if err := b.JSON(&req); err != nil {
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

type workspaceFileTarget struct {
	agentID   string
	projectID string
	sessionID string
	scope     string
}

func (m markdownTargetInfo) response(content string) map[string]any {
	return map[string]any{
		"agent_id": m.agentID,
		"name":     m.name,
		"scope":    m.scope,
		"content":  content,
	}
}

func (s *Server) markdownTarget(w http.ResponseWriter, r *http.Request) (markdownTargetInfo, bool) {
	b := bindRequest(r)
	if !s.requireStore(w) {
		return markdownTargetInfo{}, false
	}
	if _, ok := requireAdminKey(w, r); !ok {
		return markdownTargetInfo{}, false
	}
	agentID, name := b.Path("agent_id"), b.Path("name")
	if !markdownAllowlist[name] {
		writeError(w, http.StatusBadRequest, "filename not allowed", "invalid_request_error", "filename_not_allowed")
		return markdownTargetInfo{}, false
	}
	if subjectMarkdown[name] {
		subj, ok := s.resolveSubject(w, r)
		if !ok {
			return markdownTargetInfo{}, false
		}
		if _, ok := s.requireSubjectAgentReadable(w, r, subj, agentID); !ok {
			return markdownTargetInfo{}, false
		}
		return markdownTargetInfo{agentID: agentID, name: name, userID: subj.UserID, scope: "user"}, true
	}
	ag, ok := s.ensureAgentExists(w, r, agentID)
	if !ok {
		return markdownTargetInfo{}, false
	}
	return markdownTargetInfo{agentID: agentID, name: name, userID: ag.UserID, scope: "agent"}, true
}

func (s *Server) handleListWorkspaceFiles(w http.ResponseWriter, r *http.Request) {
	b := bindRequest(r)
	target, ok := s.workspaceTarget(w, r)
	if !ok {
		return
	}
	parent, ok := cleanWorkspaceParent(w, b.QueryString("parent", ""))
	if !ok {
		return
	}
	files, err := s.workspace.List(r.Context(), target.agentID, target.projectID, target.sessionID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error(), "server_error", "workspace_list_failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"agent_id":    target.agentID,
		"project_id":  target.projectID,
		"session_id":  target.sessionID,
		"scope":       target.scope,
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
