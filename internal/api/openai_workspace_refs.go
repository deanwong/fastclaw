package api

import (
	"errors"
	"fmt"
	"net/url"
	"path"
	"strings"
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
	for _, u := range req.Images {
		if err := validateChatAttachmentURL(u, "images"); err != nil {
			return err
		}
	}
	for _, u := range req.ImageURLs {
		if err := validateChatAttachmentURL(u, "imageUrls"); err != nil {
			return err
		}
	}
	for _, att := range req.Attachments {
		hasURL := strings.TrimSpace(att.URL) != ""
		hasPath := strings.TrimSpace(att.Path) != ""
		if hasURL {
			if err := validateChatAttachmentURL(att.URL, "attachments[].url"); err != nil {
				return err
			}
		}
		if !hasURL && !hasPath {
			return errors.New("attachments[].path or attachments[].url is required")
		}
	}
	return nil
}

func validateChatAttachmentURL(raw, field string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fmt.Errorf("%s must not be empty", field)
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return fmt.Errorf("%s must be an http or https URL", field)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("%s must be an http or https URL", field)
	}
	return nil
}
