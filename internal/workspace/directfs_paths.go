package workspace

import (
	"encoding/base64"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const (
	directFSAgentDir          = "agents"
	directFSTmpDir            = "tmp"
	directFSLocksDir          = "locks"
	directFSSessionsDir       = "sessions"
	directFSProjectsDir       = "projects"
	directFSSegmentPrefix     = "b64_"
	directFSSessionMarkerFile = ".fastclaw-directfs-session"
)

func directFSEncodeSegment(segment string) string {
	if directFSSafeRawSegment(segment) {
		return segment
	}
	return directFSSegmentPrefix + base64.RawURLEncoding.EncodeToString([]byte(segment))
}

func directFSDecodeSegment(segment string) (string, bool) {
	if !strings.HasPrefix(segment, directFSSegmentPrefix) {
		if directFSSafeRawSegment(segment) {
			return segment, true
		}
		return "", false
	}
	raw := strings.TrimPrefix(segment, directFSSegmentPrefix)
	data, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return "", false
	}
	return string(data), true
}

func directFSSafeRawSegment(segment string) bool {
	if segment == "" || segment == "." || segment == ".." || strings.HasPrefix(segment, directFSSegmentPrefix) {
		return false
	}
	switch segment {
	case directFSSessionsDir, directFSProjectsDir, directFSTmpDir, directFSLocksDir:
		return false
	}
	for _, r := range segment {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= 'A' && r <= 'Z':
		case r >= '0' && r <= '9':
		case r == '-' || r == '_' || r == '.':
		default:
			return false
		}
	}
	return true
}

func directFSNormalizeRoot(root string) (string, error) {
	root = strings.TrimSpace(root)
	if root == "" {
		return "", fmt.Errorf("workspace directfs root is required")
	}
	if !filepath.IsAbs(root) {
		return "", fmt.Errorf("workspace directfs root must be absolute: %q", root)
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	return filepath.Clean(abs), nil
}

func directFSValidateRoot(root string) error {
	info, err := os.Stat(root)
	if err != nil {
		if os.IsNotExist(err) {
			if err := os.MkdirAll(root, 0o755); err != nil {
				return err
			}
		} else {
			return err
		}
	} else if !info.IsDir() {
		return fmt.Errorf("workspace directfs root %s is not a directory", root)
	}
	for _, dir := range []string{directFSAgentDir, directFSTmpDir, directFSLocksDir} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			return err
		}
	}
	probe, err := os.CreateTemp(filepath.Join(root, directFSTmpDir), "probe-*")
	if err != nil {
		return fmt.Errorf("workspace directfs root is not writable: %w", err)
	}
	name := probe.Name()
	if err := probe.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	return os.Remove(name)
}

func directFSResolveUserPath(scopeRoot, logicalPath string) (string, error) {
	if err := validateStorePath(logicalPath); err != nil {
		return "", err
	}
	cleanPath := path.Clean(filepath.ToSlash(strings.Trim(logicalPath, "/")))
	if cleanPath == "." || cleanPath == "" {
		return "", fmt.Errorf("workspace: invalid path %q", logicalPath)
	}
	cleanRoot, err := filepath.Abs(scopeRoot)
	if err != nil {
		return "", err
	}
	parent := filepath.Join(cleanRoot, filepath.FromSlash(path.Dir(cleanPath)))
	resolvedParent, err := filepath.EvalSymlinks(parent)
	if err != nil {
		if os.IsNotExist(err) {
			resolvedParent, err = directFSResolveExistingParent(cleanRoot, parent)
			if err != nil {
				return "", err
			}
		} else {
			return "", err
		}
	}
	target := filepath.Join(resolvedParent, path.Base(cleanPath))
	if !directFSPathWithin(cleanRoot, target) {
		return "", fmt.Errorf("workspace: path escapes scope root")
	}
	return target, nil
}

func directFSResolveExistingParent(scopeRoot, parent string) (string, error) {
	parent = filepath.Clean(parent)
	scopeRoot = filepath.Clean(scopeRoot)
	current := parent
	for directFSPathWithin(scopeRoot, current) {
		resolved, err := filepath.EvalSymlinks(current)
		if err == nil {
			if !directFSPathWithin(scopeRoot, resolved) {
				return "", fmt.Errorf("workspace: path escapes scope root")
			}
			rel, err := filepath.Rel(current, parent)
			if err != nil {
				return "", err
			}
			return filepath.Join(resolved, rel), nil
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		next := filepath.Dir(current)
		if next == current {
			break
		}
		current = next
	}
	return "", fmt.Errorf("workspace: path escapes scope root")
}

func directFSPathWithin(root, target string) bool {
	root = filepath.Clean(root)
	target = filepath.Clean(target)
	if target == root {
		return true
	}
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func directFSIsInternalPath(rel string) bool {
	rel = filepath.ToSlash(rel)
	return rel == directFSSessionMarkerFile ||
		strings.HasSuffix(rel, "/"+directFSSessionMarkerFile) ||
		strings.Contains(rel, "/.fastclaw-directfs-tmp-") ||
		strings.HasPrefix(path.Base(rel), ".fastclaw-directfs-tmp-")
}
