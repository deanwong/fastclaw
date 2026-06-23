package sandbox

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/logx"
	workspace2 "github.com/fastclaw-ai/fastclaw/internal/workspace"
)

type dockerRuntimeGCResult struct {
	Scanned int
	Removed int
	Skipped int
	Errors  int
	DryRun  bool
}

type runtimeFinalSyncResult struct {
	Written int
	Deleted int
	Failed  int
}

func (m *dockerRuntimeManager) GC(ctx context.Context, cfg dockerRuntimeGCConfig) dockerRuntimeGCResult {
	result := dockerRuntimeGCResult{DryRun: cfg.DryRun}
	if m == nil || m.ws == nil {
		return result
	}
	stateDir := filepath.Join(m.resolver.root, "state", "docker")
	entries, err := os.ReadDir(stateDir)
	if err != nil {
		if os.IsNotExist(err) {
			return result
		}
		logx.Warn(ctx, "docker runtime gc: list state failed", "state_dir", stateDir, "error", err)
		result.Errors++
		return result
	}
	active, err := cfg.scanActiveMounts(ctx)
	if err != nil {
		logx.Warn(ctx, "docker runtime gc: active mount scan failed", "error", err)
		result.Errors++
		return result
	}
	for _, entry := range entries {
		if cfg.MaxPerRun > 0 && result.Removed >= cfg.MaxPerRun {
			break
		}
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		result.Scanned++
		statePath := filepath.Join(stateDir, entry.Name())
		if ok := m.gcStateFile(ctx, statePath, active, cfg, &result); !ok {
			result.Skipped++
		}
	}
	return result
}

func (m *dockerRuntimeManager) gcStateFile(ctx context.Context, statePath string, active map[string]bool, cfg dockerRuntimeGCConfig, result *dockerRuntimeGCResult) bool {
	state, _, err := loadDockerRuntimeState(statePath)
	if err != nil {
		logx.Warn(ctx, "docker runtime gc: state load failed", "state_path", statePath, "error", err)
		result.Errors++
		return false
	}
	if state == nil {
		return false
	}
	view := state.viewRef()
	if view.Kind == "" || view.AgentID == "" {
		logx.Warn(ctx, "docker runtime gc: invalid state scope", "state_path", statePath, "view_kind", state.ViewKind, "agent", state.AgentID)
		result.Errors++
		return false
	}
	expectedStatePath := m.resolver.runtimeStatePath(view)
	if cleanPath(expectedStatePath) != cleanPath(statePath) {
		logx.Warn(ctx, "docker runtime gc: state path mismatch",
			"state_path", statePath,
			"expected_state_path", expectedStatePath,
			"view_kind", view.Kind,
			"agent", view.AgentID,
			"project", view.ProjectID,
			"session", view.SessionID)
		result.Errors++
		return false
	}
	runtimeRoot := m.resolver.runtimeRoot(view)
	if !m.resolver.ownsRuntimeRoot(runtimeRoot) {
		logx.Warn(ctx, "docker runtime gc: runtime root outside managed root", "runtime_root", runtimeRoot, "state_path", statePath)
		result.Errors++
		return false
	}
	if active[cleanPath(runtimeRoot)] {
		logx.Debug(ctx, "docker runtime gc: skip active mount", "runtime_root", runtimeRoot, "state_path", statePath)
		return false
	}
	usedAt := runtimeLastUsed(state, runtimeRoot)
	if usedAt.IsZero() || time.Since(usedAt) < cfg.IdleTTL {
		logx.Debug(ctx, "docker runtime gc: skip recent runtime", "runtime_root", runtimeRoot, "state_path", statePath, "last_used_at", usedAt, "idle_ttl", cfg.IdleTTL)
		return false
	}
	unlock := m.lock(view)
	defer unlock()
	state, _, err = loadDockerRuntimeState(statePath)
	if err != nil {
		logx.Warn(ctx, "docker runtime gc: state reload failed", "state_path", statePath, "error", err)
		result.Errors++
		return false
	}
	if state == nil {
		return false
	}
	if !runtimeStateMatchesView(state, view) {
		logx.Warn(ctx, "docker runtime gc: state scope changed after lock",
			"state_path", statePath,
			"view_kind", state.ViewKind,
			"agent", state.AgentID,
			"project", state.ProjectID,
			"session", state.SessionID)
		result.Errors++
		return false
	}
	active, err = cfg.scanActiveMounts(ctx)
	if err != nil {
		logx.Warn(ctx, "docker runtime gc: active mount rescan failed", "runtime_root", runtimeRoot, "state_path", statePath, "error", err)
		result.Errors++
		return false
	}
	if active[cleanPath(runtimeRoot)] {
		return false
	}
	usedAt = runtimeLastUsed(state, runtimeRoot)
	if usedAt.IsZero() || time.Since(usedAt) < cfg.IdleTTL {
		logx.Debug(ctx, "docker runtime gc: skip recent runtime after state reload", "runtime_root", runtimeRoot, "state_path", statePath, "last_used_at", usedAt, "idle_ttl", cfg.IdleTTL)
		return false
	}
	if _, err := os.Stat(runtimeRoot); err != nil {
		if os.IsNotExist(err) {
			if cfg.DryRun {
				return false
			}
			if err := os.Remove(statePath); err != nil && !os.IsNotExist(err) {
				logx.Warn(ctx, "docker runtime gc: remove orphan state failed", "state_path", statePath, "error", err)
				result.Errors++
				return false
			}
			result.Removed++
			return true
		}
		logx.Warn(ctx, "docker runtime gc: stat runtime failed", "runtime_root", runtimeRoot, "error", err)
		result.Errors++
		return false
	}
	if cfg.DryRun {
		logx.Info(ctx, "docker runtime gc: dry-run candidate", "runtime_root", runtimeRoot, "state_path", statePath)
		return false
	}
	syncResult, err := m.finalSyncRuntime(ctx, view, runtimeRoot, statePath, state)
	if err != nil {
		_ = updateDockerRuntimeState(statePath, func(s *dockerRuntimeState) {
			s.LastSyncError = err.Error()
		})
		logx.Warn(ctx, "docker runtime gc: final sync failed", "runtime_root", runtimeRoot, "state_path", statePath, "error", err)
		result.Errors++
		return false
	}
	if err := m.removeRuntimeForGC(ctx, runtimeRoot, statePath); err != nil {
		logx.Warn(ctx, "docker runtime gc: remove runtime failed", "runtime_root", runtimeRoot, "state_path", statePath, "error", err)
		result.Errors++
		return false
	}
	result.Removed++
	logx.Info(ctx, "docker runtime gc: removed runtime", "runtime_root", runtimeRoot, "state_path", statePath, "written", syncResult.Written, "deleted", syncResult.Deleted, "failed", syncResult.Failed)
	return true
}

func (m *dockerRuntimeManager) finalSyncRuntime(ctx context.Context, view workspace2.ViewRef, runtimeRoot, statePath string, state *dockerRuntimeState) (runtimeFinalSyncResult, error) {
	var result runtimeFinalSyncResult
	if m.ws == nil || m.ws.Store == nil {
		return result, errors.New("workspace store unavailable")
	}
	err := walkRuntimeFiles(runtimeRoot, func(path, absPath string, info os.FileInfo) error {
		fileState, hasState := state.Files[path]
		if hasState && tombstoneMatchesFileInfo(fileState, info) {
			return nil
		}
		if catalogInfo, err := m.ws.Store.Stat(ctx, view.AgentID, view.ProjectID, view.SessionID, path); err == nil &&
			catalogInfo.Size == info.Size() &&
			safeToSkipRuntimeUpload(fileState, hasState, info) {
			return nil
		}
		f, err := os.Open(absPath)
		if err != nil {
			return err
		}
		defer f.Close()
		if err := m.ws.Store.Put(ctx, view.AgentID, view.ProjectID, view.SessionID, path, f, info.Size(), ""); err != nil {
			result.Failed++
			return fmt.Errorf("put %s: %w", path, err)
		}
		result.Written++
		return nil
	})
	if err != nil {
		return result, err
	}
	for path, fileState := range state.Files {
		if !fileState.DeletedFromCatalog {
			continue
		}
		if err := m.ws.Store.Delete(ctx, view.AgentID, view.ProjectID, view.SessionID, path); err != nil {
			if errors.Is(err, workspace2.ErrNotFound) {
				continue
			}
			result.Failed++
			return result, fmt.Errorf("delete %s: %w", path, err)
		}
		result.Deleted++
		delete(state.Files, path)
	}
	state.LastSnapshotSyncAt = time.Now().UTC()
	state.LastSyncError = ""
	if err := saveDockerRuntimeState(statePath, state); err != nil {
		return result, err
	}
	return result, nil
}

func walkRuntimeFiles(root string, visit func(path, absPath string, info os.FileInfo) error) error {
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if rel != "." && (workspace2.IsRuntimeOnlyPath(rel) || strings.HasPrefix(rel, ".fastclaw-conflicts/")) {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if !workspace2.ShouldPersistPathToCatalog(rel) {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		return visit(rel, path, info)
	})
	return err
}

func snapshotRuntimeFiles(root string) (map[string][]byte, error) {
	out := make(map[string][]byte)
	err := walkRuntimeFiles(root, func(path, absPath string, _ os.FileInfo) error {
		data, err := os.ReadFile(absPath)
		if err != nil {
			return err
		}
		out[path] = data
		return nil
	})
	return out, err
}

func (m *dockerRuntimeManager) removeRuntimeForGC(ctx context.Context, runtimeRoot, statePath string) error {
	if !m.resolver.ownsRuntimeRoot(runtimeRoot) {
		return fmt.Errorf("runtime root outside managed root: %s", runtimeRoot)
	}
	gcRoot := filepath.Join(m.resolver.root, "gc")
	if err := os.MkdirAll(gcRoot, 0o755); err != nil {
		return err
	}
	quarantine := filepath.Join(gcRoot, fmt.Sprintf("%s.%d", filepath.Base(statePath), time.Now().UnixNano()))
	if err := os.Rename(runtimeRoot, quarantine); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if err := os.RemoveAll(quarantine); err != nil {
		return err
	}
	if err := os.Remove(statePath); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func runtimeStateMatchesView(state *dockerRuntimeState, view workspace2.ViewRef) bool {
	return state != nil &&
		state.ViewKind == string(view.Kind) &&
		state.AgentID == view.AgentID &&
		state.ProjectID == view.ProjectID &&
		state.SessionID == view.SessionID &&
		state.ScopeTuple == runtimeScopeTuple(view)
}

func runtimeLastUsed(state *dockerRuntimeState, root string) time.Time {
	if state != nil {
		if !state.LastUsedAt.IsZero() {
			return state.LastUsedAt
		}
		if !state.LastSnapshotSyncAt.IsZero() {
			return state.LastSnapshotSyncAt
		}
		if !state.LastCatalogWatermark.IsZero() {
			return state.LastCatalogWatermark
		}
	}
	info, err := os.Stat(root)
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}

func tombstoneMatchesData(fileState dockerRuntimeFileState, runtimePath string, size int64) bool {
	if !fileState.DeletedFromCatalog || fileState.TombstoneSize != size {
		return false
	}
	info, err := os.Stat(runtimePath)
	if err != nil {
		return false
	}
	return info.ModTime().Unix() == fileState.TombstoneModTimeUnix
}

func tombstoneMatchesFileInfo(fileState dockerRuntimeFileState, info os.FileInfo) bool {
	return fileState.DeletedFromCatalog &&
		fileState.TombstoneSize == info.Size() &&
		fileState.TombstoneModTimeUnix == info.ModTime().Unix()
}

func stateFileMatchesFileInfo(fileState dockerRuntimeFileState, info os.FileInfo) bool {
	return fileState.Size == info.Size() && fileState.ModTimeUnix == info.ModTime().Unix()
}

func safeToSkipRuntimeUpload(fileState dockerRuntimeFileState, hasState bool, info os.FileInfo) bool {
	if !hasState || fileState.Source != dockerRuntimeFileSourceSandbox {
		return true
	}
	return stateFileMatchesFileInfo(fileState, info)
}

func cleanPath(path string) string {
	if path == "" {
		return ""
	}
	if abs, err := filepath.Abs(path); err == nil {
		return filepath.Clean(abs)
	}
	return filepath.Clean(path)
}
