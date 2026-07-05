package api

import (
	"errors"
	"net/http"
	"path"
	"strings"

	"github.com/fastclaw-ai/fastclaw/internal/logx"
	"github.com/fastclaw-ai/fastclaw/internal/store"
)

func cleanChatWorkspacePath(raw string) (string, error) {
	p := strings.Trim(strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/"), "/")
	if p == "" {
		return "", errors.New("workspace path is required")
	}
	cleaned := path.Clean(p)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || path.IsAbs(cleaned) {
		return "", errors.New("invalid workspace path")
	}
	return cleaned, nil
}

func workspaceAttachmentPaths(atts []attachmentRequest) ([]string, error) {
	if len(atts) == 0 {
		return nil, nil
	}
	paths := make([]string, 0, len(atts))
	for _, att := range atts {
		p, err := cleanChatWorkspacePath(att.Path)
		if err != nil {
			return nil, err
		}
		paths = append(paths, p)
	}
	return paths, nil
}

func validateChatAttachmentTransport(req chatCompletionRequest) error {
	if len(req.Images) > 0 || len(req.ImageURLs) > 0 {
		return errors.New("chat does not accept images/imageUrls; upload via /v1/agents/{agent_id}/workspace/files/upload and reference attachments[].path")
	}
	for _, att := range req.Attachments {
		if strings.TrimSpace(att.URL) != "" {
			return errors.New("chat does not accept attachments[].url; upload via /v1/agents/{agent_id}/workspace/files/upload and reference attachments[].path")
		}
		if strings.TrimSpace(att.Path) == "" {
			return errors.New("attachments[].path is required")
		}
	}
	return nil
}

func (s *Server) resolveChatSessionProject(r *http.Request, agentID, sessionKey, userID string) string {
	if s.store == nil || agentID == "" || sessionKey == "" || userID == "" {
		return ""
	}
	projectID, err := s.store.LookupSessionProject(r.Context(), userID, agentID, sessionKey)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			logx.Warn(r.Context(), "lookup chat session project failed",
				"user", userID, "agent", agentID, "session", sessionKey, "error", err)
		}
		return ""
	}
	return projectID
}
