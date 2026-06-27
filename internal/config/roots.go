package config

import (
	"os"
	"path/filepath"
	"strings"
)

const (
	envRuntimeRoot   = "FASTCLAW_RUNTIME_ROOT"
	envWorkspaceRoot = "FASTCLAW_WORKSPACE_ROOT"
)

// RuntimeRootDir returns the node-local FastClaw root. It falls back to
// FASTCLAW_HOME so existing deployments keep their current layout.
func RuntimeRootDir() (string, error) {
	if root, ok := rootDirFromEnv(envRuntimeRoot); ok {
		return root, nil
	}
	return HomeDir()
}

// RuntimeLogsDir returns the node-local logs directory under the runtime root.
// It falls back to FASTCLAW_HOME/logs for legacy deployments.
func RuntimeLogsDir() (string, error) {
	root, err := RuntimeRootDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "logs"), nil
}

// WorkspaceRootDir returns the shared FastClaw root for skills, users,
// agents, and workspace views. It falls back to FASTCLAW_HOME.
func WorkspaceRootDir() (string, error) {
	if root, ok := rootDirFromEnv(envWorkspaceRoot); ok {
		return root, nil
	}
	return HomeDir()
}

// SQLiteDir returns the directory for the default sqlite database file.
// SQLite stays under FASTCLAW_HOME for compatibility and explicit operator
// control; use FASTCLAW_STORAGE_DSN to move it.
func SQLiteDir() (string, error) {
	return HomeDir()
}

func SkillsDir() (string, error) {
	root, err := WorkspaceRootDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "skills"), nil
}

func UserSkillsDir(userID string) (string, error) {
	root, err := WorkspaceRootDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "users", userID, "skills"), nil
}

func WorkspaceStoreRootDir() (string, error) {
	root, err := WorkspaceRootDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "workspace-store"), nil
}

func rootDirFromEnv(key string) (string, bool) {
	ensureDotEnvLoaded()
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return "", false
	}
	return filepath.Clean(expandPath(os.ExpandEnv(raw))), true
}
