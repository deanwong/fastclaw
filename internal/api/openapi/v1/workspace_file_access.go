package v1

import (
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"path/filepath"
	"strings"

	"github.com/fastclaw-ai/fastclaw/internal/workspace"
)

const maxWorkspaceTextPreviewBytes int64 = 1 << 20
const maxWorkspaceUploadBytes int64 = 100 << 20

func (s *Server) handleUploadWorkspaceFile(w http.ResponseWriter, r *http.Request) {
	b := bindRequest(r)
	target, ok := s.workspaceTarget(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxWorkspaceUploadBytes)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		writeError(w, http.StatusBadRequest, "invalid multipart form", "invalid_request_error", "invalid_multipart")
		return
	}
	src, header, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "file is required", "invalid_request_error", "file_required")
		return
	}
	defer src.Close()
	if header.Size > maxWorkspaceUploadBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "file is too large", "invalid_request_error", "file_too_large")
		return
	}
	filePath, ok := cleanWorkspaceUploadPath(w, b.QueryString("path", ""), header.Filename)
	if !ok {
		return
	}
	contentType := workspaceFileContentType(filePath, header.Header.Get("Content-Type"))
	if err := s.workspace.Put(r.Context(), target.agentID, target.projectID, target.sessionID, filePath, src, header.Size, contentType); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error(), "server_error", "workspace_upload_failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"agent_id":     target.agentID,
		"project_id":   target.projectID,
		"session_id":   target.sessionID,
		"scope":        target.scope,
		"path":         filePath,
		"name":         path.Base(filePath),
		"size":         header.Size,
		"content_type": contentType,
	})
}

func (s *Server) handleGetWorkspaceFileContent(w http.ResponseWriter, r *http.Request) {
	b := bindRequest(r)
	target, ok := s.workspaceTarget(w, r)
	if !ok {
		return
	}
	filePath, ok := cleanWorkspaceFilePath(w, b.QueryString("path", ""))
	if !ok {
		return
	}
	info, err := s.workspace.Stat(r.Context(), target.agentID, target.projectID, target.sessionID, filePath)
	if err != nil {
		writeWorkspaceReadError(w, err, "workspace_stat_failed")
		return
	}
	if info.Size > maxWorkspaceTextPreviewBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "file is too large for text preview", "invalid_request_error", "file_too_large")
		return
	}
	contentType := workspaceFileContentType(filePath, info.ContentType)
	if !isWorkspaceTextPreview(filePath, contentType) {
		writeError(w, http.StatusUnsupportedMediaType, "file is not supported for text preview", "invalid_request_error", "unsupported_file_preview")
		return
	}
	rc, err := s.workspace.Get(r.Context(), target.agentID, target.projectID, target.sessionID, filePath)
	if err != nil {
		writeWorkspaceReadError(w, err, "workspace_read_failed")
		return
	}
	defer rc.Close()
	limited := io.LimitReader(rc, maxWorkspaceTextPreviewBytes+1)
	data, err := io.ReadAll(limited)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error(), "server_error", "workspace_read_failed")
		return
	}
	if int64(len(data)) > maxWorkspaceTextPreviewBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "file is too large for text preview", "invalid_request_error", "file_too_large")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"agent_id":      target.agentID,
		"project_id":    target.projectID,
		"session_id":    target.sessionID,
		"scope":         target.scope,
		"path":          filePath,
		"content":       string(data),
		"encoding":      "utf-8",
		"size":          len(data),
		"content_type":  contentType,
		"download_only": false,
	})
}

func (s *Server) handleDownloadWorkspaceFile(w http.ResponseWriter, r *http.Request) {
	b := bindRequest(r)
	target, ok := s.workspaceTarget(w, r)
	if !ok {
		return
	}
	filePath, ok := cleanWorkspaceFilePath(w, b.QueryString("path", ""))
	if !ok {
		return
	}
	info, err := s.workspace.Stat(r.Context(), target.agentID, target.projectID, target.sessionID, filePath)
	if err != nil {
		writeWorkspaceReadError(w, err, "workspace_stat_failed")
		return
	}
	rc, err := s.workspace.Get(r.Context(), target.agentID, target.projectID, target.sessionID, filePath)
	if err != nil {
		writeWorkspaceReadError(w, err, "workspace_read_failed")
		return
	}
	defer rc.Close()
	contentType := workspaceFileContentType(filePath, info.ContentType)
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", workspaceAttachmentDisposition(filePath))
	if info.Size >= 0 {
		w.Header().Set("Content-Length", fmt.Sprintf("%d", info.Size))
	}
	_, _ = io.Copy(w, rc)
}

func (s *Server) workspaceTarget(w http.ResponseWriter, r *http.Request) (workspaceFileTarget, bool) {
	b := bindRequest(r)
	if !s.requireStore(w) {
		return workspaceFileTarget{}, false
	}
	if _, ok := requireAdminKey(w, r); !ok {
		return workspaceFileTarget{}, false
	}
	if s.workspace == nil {
		writeError(w, http.StatusInternalServerError, "workspace store not configured", "server_error", "workspace_not_configured")
		return workspaceFileTarget{}, false
	}
	subj, _ := subjectFromContext(r.Context())
	agentID := b.Path("agent_id")
	if _, ok := s.requireSubjectAgentReadable(w, r, subj, agentID); !ok {
		return workspaceFileTarget{}, false
	}
	sessionID := b.QueryString("session_id", "")
	projectID := b.QueryString("project_id", "")
	scope := b.QueryString("scope", "")
	if sessionID == "" && projectID == "" {
		writeError(w, http.StatusBadRequest, "session_id or project_id is required", "invalid_request_error", "workspace_scope_required")
		return workspaceFileTarget{}, false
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
		return workspaceFileTarget{}, false
	}
	if sessionID != "" {
		sess, err := s.store.GetSession(r.Context(), subj.UserID, agentID, sessionID)
		if err != nil {
			writeError(w, http.StatusNotFound, "session not found", "not_found_error", "session_not_found")
			return workspaceFileTarget{}, false
		}
		if projectID != "" && sess.ProjectID != "" && projectID != sess.ProjectID {
			writeError(w, http.StatusBadRequest, "project_id does not match session", "invalid_request_error", "project_session_mismatch")
			return workspaceFileTarget{}, false
		}
		if projectID == "" {
			projectID = sess.ProjectID
		}
	} else if projectID != "" {
		if _, err := s.store.GetProject(r.Context(), subj.UserID, agentID, projectID); err != nil {
			writeError(w, http.StatusNotFound, "project not found", "not_found_error", "project_not_found")
			return workspaceFileTarget{}, false
		}
	}
	if scope == "session" && sessionID == "" {
		writeError(w, http.StatusBadRequest, "session_id is required for session scope", "invalid_request_error", "session_scope_required")
		return workspaceFileTarget{}, false
	}
	if scope == "project" && projectID == "" {
		writeError(w, http.StatusBadRequest, "project_id is required for project scope", "invalid_request_error", "project_scope_required")
		return workspaceFileTarget{}, false
	}
	if scope == "project" {
		sessionID = ""
	}
	return workspaceFileTarget{agentID: agentID, projectID: projectID, sessionID: sessionID, scope: scope}, true
}

func cleanWorkspaceFilePath(w http.ResponseWriter, raw string) (string, bool) {
	p, ok := cleanWorkspaceParent(w, raw)
	if !ok {
		return "", false
	}
	if p == "" {
		writeError(w, http.StatusBadRequest, "path is required", "invalid_request_error", "path_required")
		return "", false
	}
	return p, true
}

func cleanWorkspaceUploadPath(w http.ResponseWriter, raw, filename string) (string, bool) {
	raw = strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	if raw == "" {
		filename = strings.ReplaceAll(strings.TrimSpace(filename), "\\", "/")
		raw = path.Base(filename)
	}
	p, ok := cleanWorkspaceFilePath(w, raw)
	if !ok {
		return "", false
	}
	if p == "." || p == "/" {
		writeError(w, http.StatusBadRequest, "path is required", "invalid_request_error", "path_required")
		return "", false
	}
	return p, true
}

func workspaceFileContentType(filePath, stored string) string {
	if strings.TrimSpace(stored) != "" {
		return stored
	}
	if ctype := mime.TypeByExtension(strings.ToLower(filepath.Ext(filePath))); ctype != "" {
		return ctype
	}
	return "application/octet-stream"
}

func isWorkspaceTextPreview(filePath, contentType string) bool {
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err == nil {
		if strings.HasPrefix(mediaType, "text/") {
			return true
		}
		switch mediaType {
		case "application/json", "application/x-ndjson", "application/xml", "application/yaml", "application/x-yaml",
			"application/javascript", "application/typescript":
			return true
		}
	}
	switch strings.ToLower(filepath.Ext(filePath)) {
	case ".md", ".markdown", ".txt", ".log", ".json", ".jsonl", ".yaml", ".yml", ".xml", ".csv", ".tsv",
		".go", ".py", ".java", ".js", ".jsx", ".ts", ".tsx", ".css", ".scss", ".less", ".html", ".htm",
		".sh", ".bash", ".zsh", ".fish", ".sql", ".toml", ".ini", ".conf", ".cfg", ".env", ".dockerfile",
		".rs", ".c", ".h", ".cpp", ".hpp", ".cs", ".rb", ".php", ".swift", ".kt", ".kts", ".scala",
		".vue", ".svelte", ".lock", ".mod", ".sum":
		return true
	}
	base := strings.ToLower(filepath.Base(filePath))
	return base == "dockerfile" || base == "makefile" || base == "readme" || base == "license"
}

func workspaceAttachmentDisposition(filePath string) string {
	base := filepath.Base(filePath)
	var ascii strings.Builder
	for _, r := range base {
		if r < 0x20 || r > 0x7e || r == '"' || r == '\\' {
			ascii.WriteByte('_')
			continue
		}
		ascii.WriteRune(r)
	}
	return fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`, ascii.String(), url.PathEscape(base))
}

func writeWorkspaceReadError(w http.ResponseWriter, err error, code string) {
	if errors.Is(err, workspace.ErrNotFound) {
		writeError(w, http.StatusNotFound, "workspace file not found", "not_found_error", "workspace_file_not_found")
		return
	}
	writeError(w, http.StatusInternalServerError, err.Error(), "server_error", code)
}
