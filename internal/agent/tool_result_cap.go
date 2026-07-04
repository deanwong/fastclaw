package agent

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/fastclaw-ai/fastclaw/internal/logx"
	"github.com/fastclaw-ai/fastclaw/internal/store"
)

const (
	maxToolResultBytes      = 256 * 1024
	maxToolResultArtifact   = 16 * 1024 * 1024
	toolResultHeadBytes     = 192 * 1024
	toolResultTailBytes     = 64 * 1024
	toolResultNoticeMaxByte = "[System notice] Tool output truncated: original output was %d bytes; showing the first %d bytes and last %d bytes.\n"
)

var unsafeToolResultPathChar = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

type toolResultArtifactRequest struct {
	ToolName   string
	ToolCallID string
	TurnID     string
	ProjectID  string
	SessionID  string
	WorkingDir string
}

func (a *Agent) capToolResultContent(ctx context.Context, req toolResultArtifactRequest, content string) string {
	if len(content) <= maxToolResultBytes {
		return content
	}
	relPath, saved, fileTruncated := a.saveToolResultArtifact(ctx, req, content)
	return capToolResultContent(content, toolResultArtifactInfo{
		Path:          relPath,
		Saved:         saved,
		FileTruncated: fileTruncated,
	})
}

type toolResultArtifactInfo struct {
	Path          string
	Saved         bool
	FileTruncated bool
}

func capToolResultContent(content string, artifact toolResultArtifactInfo) string {
	if len(content) <= maxToolResultBytes {
		return content
	}
	headBytes := toolResultHeadBytes
	tailBytes := toolResultTailBytes
	for {
		omitted := len(content) - headBytes - tailBytes
		notice := toolResultNotice(len(content), headBytes, tailBytes, artifact)
		marker := fmt.Sprintf("\n\n[... %d bytes omitted ...]\n", omitted)
		overLimit := len(notice) + headBytes + len(marker) + tailBytes - maxToolResultBytes
		if overLimit <= 0 {
			head := content[:headBytes]
			tail := content[len(content)-tailBytes:]
			return notice + head + marker + tail
		}
		headBytes -= overLimit
		if headBytes < 0 {
			headBytes = 0
		}
	}
}

func toolResultNotice(originalBytes, headBytes, tailBytes int, artifact toolResultArtifactInfo) string {
	var b strings.Builder
	fmt.Fprintf(&b, toolResultNoticeMaxByte, originalBytes, headBytes, tailBytes)
	if artifact.Path != "" {
		if artifact.Saved {
			fmt.Fprintf(&b, "Full output artifact: %s\n", artifact.Path)
			fmt.Fprintf(&b, "Artifact limit: %d bytes; artifact truncated: %t\n", maxToolResultArtifact, artifact.FileTruncated)
			fmt.Fprintf(&b, "Inspect with: tail -200 %s\n", artifact.Path)
			fmt.Fprintf(&b, "              grep -n \"error\" %s\n", artifact.Path)
			fmt.Fprintf(&b, "              sed -n '1000,1100p' %s\n", artifact.Path)
		} else {
			fmt.Fprintf(&b, "Full output artifact could not be saved at: %s\n", artifact.Path)
		}
	}
	return b.String()
}

func (a *Agent) saveToolResultArtifact(ctx context.Context, req toolResultArtifactRequest, content string) (string, bool, bool) {
	relPath := toolResultArtifactPath(req)
	data, truncated := toolResultArtifactBytes(content)
	saved := false
	if a != nil && a.workspaceStore != nil && a.agentID != "" && req.SessionID != "" {
		err := a.workspaceStore.Put(ctx, a.agentID, req.ProjectID, req.SessionID, relPath, bytes.NewReader(data), int64(len(data)), "text/plain; charset=utf-8")
		if err != nil {
			logx.Warn(ctx, "save tool result artifact to workspace store failed", "agent", a.name, "path", relPath, "error", err)
		} else {
			saved = true
		}
	}
	if req.WorkingDir != "" {
		if err := writeToolResultArtifactLocal(req.WorkingDir, relPath, data); err != nil {
			logx.Warn(ctx, "save tool result artifact to working dir failed", "agent", a.name, "path", relPath, "error", err)
		} else {
			saved = true
		}
	}
	return relPath, saved, truncated
}

func toolResultArtifactBytes(content string) ([]byte, bool) {
	if len(content) <= maxToolResultArtifact {
		return []byte(content), false
	}
	headBytes := maxToolResultArtifact * 3 / 4
	tailBytes := maxToolResultArtifact - headBytes
	for {
		omitted := len(content) - headBytes - tailBytes
		notice := fmt.Sprintf("[System notice] Tool output artifact truncated: original output was %d bytes; saved first %d bytes and last %d bytes.\n\n", len(content), headBytes, tailBytes)
		marker := fmt.Sprintf("\n\n[... %d bytes omitted from artifact ...]\n", omitted)
		overLimit := len(notice) + headBytes + len(marker) + tailBytes - maxToolResultArtifact
		if overLimit <= 0 {
			data := make([]byte, 0, maxToolResultArtifact)
			data = append(data, notice...)
			data = append(data, content[:headBytes]...)
			data = append(data, marker...)
			data = append(data, content[len(content)-tailBytes:]...)
			return data, true
		}
		headBytes -= overLimit
		if headBytes < 0 {
			headBytes = 0
		}
	}
}

func toolResultArtifactPath(req toolResultArtifactRequest) string {
	turnID := safeToolResultPathPart(req.TurnID)
	if turnID == "" {
		turnID = "unknown-turn"
	}
	name := safeToolResultPathPart(req.ToolName)
	if name == "" {
		name = "tool"
	}
	callID := safeToolResultPathPart(req.ToolCallID)
	if callID == "" {
		callID = "unknown-call"
	}
	return filepath.ToSlash(filepath.Join("tool-results", turnID, name+"-"+callID+".log"))
}

func safeToolResultPathPart(s string) string {
	s = strings.Trim(unsafeToolResultPathChar.ReplaceAllString(s, "_"), "._-")
	if len(s) > 96 {
		s = s[:96]
	}
	return s
}

func writeToolResultArtifactLocal(workDir, relPath string, data []byte) error {
	cleanRel := filepath.Clean(filepath.FromSlash(relPath))
	if filepath.IsAbs(cleanRel) || cleanRel == ".." || strings.HasPrefix(cleanRel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("invalid artifact path %q", relPath)
	}
	full := filepath.Join(workDir, cleanRel)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return err
	}
	return os.WriteFile(full, data, 0o644)
}

func toolResultArtifactRequestFor(ctx context.Context, result toolCallResult, tcID string, turnStateWorkingDir, projectID, sessionID string) toolResultArtifactRequest {
	return toolResultArtifactRequest{
		ToolName:   result.toolName,
		ToolCallID: tcID,
		TurnID:     store.TurnIDFromContext(ctx),
		ProjectID:  projectID,
		SessionID:  sessionID,
		WorkingDir: turnStateWorkingDir,
	}
}
