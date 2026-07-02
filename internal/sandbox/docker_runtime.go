package sandbox

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/logx"
	workspace2 "github.com/fastclaw-ai/fastclaw/internal/workspace"
)

type dockerRuntimeManager struct {
	resolver dockerRuntimeResolver
	ws       *workspace2.WorkspaceRuntime

	lockMu sync.Mutex
	locks  map[string]*sync.Mutex
}

func newDockerRuntimeManager(home string, ws *workspace2.WorkspaceRuntime) *dockerRuntimeManager {
	return &dockerRuntimeManager{
		resolver: newDockerRuntimeResolver(home),
		ws:       ws,
		locks:    make(map[string]*sync.Mutex),
	}
}

func (m *dockerRuntimeManager) runtimeView(agentID, projectID, sessionID string) workspace2.ViewRef {
	view := workspace2.ViewRef{Kind: workspace2.ViewKindAgentTree, AgentID: agentID, ProjectID: projectID, SessionID: sessionID}
	switch {
	case projectID != "" && sessionID != "":
		view.Kind = workspace2.ViewKindProjectTree
	case projectID != "":
		view.Kind = workspace2.ViewKindProjectTree
	case sessionID != "":
		view.Kind = workspace2.ViewKindSession
	}
	return view
}

func (m *dockerRuntimeManager) lock(view workspace2.ViewRef) func() {
	key := runtimeScopeKey(view)
	m.lockMu.Lock()
	mu := m.locks[key]
	if mu == nil {
		mu = &sync.Mutex{}
		m.locks[key] = mu
	}
	m.lockMu.Unlock()
	mu.Lock()
	return mu.Unlock
}

func (m *dockerRuntimeManager) workspaceBackend() (workspace2.WorkspaceBackend, error) {
	if m == nil || m.ws == nil {
		return nil, fmt.Errorf("docker runtime manager unavailable")
	}
	if m.ws.Backend != nil {
		return m.ws.Backend, nil
	}
	return nil, fmt.Errorf("workspace backend unavailable")
}

func (m *dockerRuntimeManager) prepareRuntime(ctx context.Context, view workspace2.ViewRef) (string, int64, error) {
	if m == nil || m.ws == nil {
		return "", 0, fmt.Errorf("docker runtime manager unavailable")
	}
	unlock := m.lock(view)
	defer unlock()

	backend, err := m.workspaceBackend()
	if err != nil {
		return "", 0, err
	}
	runtimeView, err := backend.RuntimeView(ctx, view)
	if err != nil {
		return "", 0, err
	}
	if runtimeView.Mode == workspace2.RuntimeViewDirect {
		if runtimeView.Workdir != "" {
			if err := os.MkdirAll(filepath.Join(runtimeView.Root, filepath.FromSlash(runtimeView.Workdir)), 0o755); err != nil {
				return "", 0, err
			}
		} else if err := os.MkdirAll(runtimeView.Root, 0o755); err != nil {
			return "", 0, err
		}
		logx.Debug(ctx, "docker runtime prepare direct view",
			"view_kind", view.Kind,
			"agent", view.AgentID,
			"project", view.ProjectID,
			"session", view.SessionID,
			"workspace_root", runtimeView.Root,
			"workspace_revision", runtimeView.Revision)
		return runtimeView.Root, runtimeView.Revision, nil
	}
	if runtimeView.Mode != workspace2.RuntimeViewMaterialized {
		return "", 0, fmt.Errorf("docker runtime view mode %q is not supported", runtimeView.Mode)
	}
	if err := m.resolver.ensureParents(view); err != nil {
		return "", 0, err
	}
	revision := runtimeView.Revision
	rev := workspace2.ViewRevision{ViewRef: view, Revision: revision, Watermark: runtimeView.Watermark}
	runtimeRoot := m.resolver.runtimeRoot(view)
	if err := os.MkdirAll(runtimeRoot, 0o755); err != nil {
		return "", 0, err
	}
	logx.Debug(ctx, "docker runtime prepare",
		"view_kind", view.Kind,
		"agent", view.AgentID,
		"project", view.ProjectID,
		"session", view.SessionID,
		"runtime_root", runtimeRoot,
		"source_workspace_root", runtimeView.Root,
		"revision", revision)
	if err := m.reconcileRuntimeRoot(ctx, view, runtimeRoot, runtimeView.Root, rev); err != nil {
		return "", 0, err
	}
	return runtimeRoot, revision, nil
}

func (m *dockerRuntimeManager) reconcileIfStale(ctx context.Context, view workspace2.ViewRef) error {
	if m == nil || m.ws == nil {
		return nil
	}
	backend, err := m.workspaceBackend()
	if err != nil {
		return err
	}
	runtimeView, err := backend.RuntimeView(ctx, view)
	if err != nil {
		return err
	}
	if runtimeView.Mode == workspace2.RuntimeViewDirect {
		return nil
	}
	rev, err := backend.CurrentViewRevision(ctx, view.AgentID, view.ProjectID, view.SessionID)
	if err != nil {
		return err
	}

	unlock := m.lock(view)
	defer unlock()

	statePath := m.resolver.runtimeStatePath(view)
	state, _, err := loadDockerRuntimeState(statePath)
	if err != nil {
		return err
	}
	if state != nil && state.LastCatalogRevision == rev.Revision {
		return nil
	}
	if runtimeView.Mode != workspace2.RuntimeViewMaterialized {
		return fmt.Errorf("docker runtime view mode %q is not supported", runtimeView.Mode)
	}
	revision := runtimeView.Revision
	runtimeRoot := m.resolver.runtimeRoot(view)
	if err := os.MkdirAll(runtimeRoot, 0o755); err != nil {
		return err
	}
	logx.Debug(ctx, "docker runtime reconcile stale",
		"view_kind", view.Kind,
		"agent", view.AgentID,
		"project", view.ProjectID,
		"session", view.SessionID,
		"runtime_root", runtimeRoot,
		"source_workspace_root", runtimeView.Root,
		"current_revision", rev.Revision,
		"target_revision", revision)
	rev.Revision = revision
	rev.Watermark = runtimeView.Watermark
	return m.reconcileRuntimeRoot(ctx, view, runtimeRoot, runtimeView.Root, rev)
}

func (m *dockerRuntimeManager) tombstoneFor(agentID, projectID, sessionID, path string) (dockerRuntimeFileState, bool, error) {
	if m == nil {
		return dockerRuntimeFileState{}, false, nil
	}
	view := m.runtimeView(agentID, projectID, sessionID)
	if m.isDirectRuntimeView(context.Background(), view) {
		return dockerRuntimeFileState{}, false, nil
	}
	unlock := m.lock(view)
	defer unlock()
	statePath := m.resolver.runtimeStatePath(view)
	runtimePath := filepath.Join(m.resolver.runtimeRoot(view), filepath.FromSlash(path))
	state, _, err := loadDockerRuntimeState(statePath)
	if err != nil || state == nil {
		return dockerRuntimeFileState{}, false, err
	}
	fileState, ok := state.Files[path]
	if !ok || !fileState.DeletedFromCatalog {
		return dockerRuntimeFileState{}, false, nil
	}
	info, statErr := os.Stat(runtimePath)
	switch {
	case os.IsNotExist(statErr):
		return fileState, true, nil
	case statErr != nil:
		return dockerRuntimeFileState{}, false, statErr
	case info.Size() != fileState.TombstoneSize || info.ModTime().Unix() != fileState.TombstoneModTimeUnix:
		return dockerRuntimeFileState{}, false, nil
	}
	return fileState, true, nil
}

func (m *dockerRuntimeManager) markUsed(agentID, projectID, sessionID string, when time.Time) error {
	if m == nil {
		return nil
	}
	view := m.runtimeView(agentID, projectID, sessionID)
	if m.isDirectRuntimeView(context.Background(), view) {
		return nil
	}
	unlock := m.lock(view)
	defer unlock()
	return updateDockerRuntimeState(m.resolver.runtimeStatePath(view), func(state *dockerRuntimeState) {
		state.LastUsedAt = when.UTC()
	})
}

func (m *dockerRuntimeManager) markSnapshotSync(agentID, projectID, sessionID string, when time.Time, syncErr error) error {
	if m == nil {
		return nil
	}
	view := m.runtimeView(agentID, projectID, sessionID)
	if m.isDirectRuntimeView(context.Background(), view) {
		return nil
	}
	unlock := m.lock(view)
	defer unlock()
	return updateDockerRuntimeState(m.resolver.runtimeStatePath(view), func(state *dockerRuntimeState) {
		if syncErr != nil {
			state.LastSyncError = syncErr.Error()
			return
		}
		state.LastSnapshotSyncAt = when.UTC()
		state.LastSyncError = ""
	})
}

func (m *dockerRuntimeManager) runtimeFileNeedsCatalogUpload(agentID, projectID, sessionID, path string, size int64) (bool, error) {
	if m == nil {
		return false, nil
	}
	view := m.runtimeView(agentID, projectID, sessionID)
	if m.isDirectRuntimeView(context.Background(), view) {
		return false, nil
	}
	unlock := m.lock(view)
	defer unlock()

	state, _, err := loadDockerRuntimeState(m.resolver.runtimeStatePath(view))
	if err != nil {
		return true, err
	}
	if state == nil {
		return true, nil
	}
	fileState, ok := state.Files[path]
	if !ok {
		return true, nil
	}
	if fileState.Source == dockerRuntimeFileSourceSandbox {
		return true, nil
	}
	runtimePath := filepath.Join(m.resolver.runtimeRoot(view), filepath.FromSlash(path))
	info, err := os.Stat(runtimePath)
	if err != nil {
		return true, err
	}
	if info.Size() != size {
		return true, nil
	}
	return info.Size() != fileState.Size || info.ModTime().Unix() != fileState.ModTimeUnix, nil
}

func (m *dockerRuntimeManager) markCatalogSynced(agentID, projectID, sessionID, path string, data []byte) error {
	if m == nil {
		return nil
	}
	view := m.runtimeView(agentID, projectID, sessionID)
	if m.isDirectRuntimeView(context.Background(), view) {
		return nil
	}
	unlock := m.lock(view)
	defer unlock()

	statePath := m.resolver.runtimeStatePath(view)
	runtimePath := filepath.Join(m.resolver.runtimeRoot(view), filepath.FromSlash(path))
	state, _, err := loadDockerRuntimeState(statePath)
	if err != nil {
		return err
	}
	if state == nil {
		state = &dockerRuntimeState{
			ViewKind:   string(view.Kind),
			AgentID:    view.AgentID,
			ProjectID:  view.ProjectID,
			SessionID:  view.SessionID,
			ScopeTuple: runtimeScopeTuple(view),
			Files:      make(map[string]dockerRuntimeFileState),
		}
	}
	fileState := state.Files[path]
	current, readErr := os.ReadFile(runtimePath)
	if readErr == nil && !bytes.Equal(current, data) {
		fileState.Source = dockerRuntimeFileSourceSandbox
		fileState.Size = int64(len(current))
		if info, statErr := os.Stat(runtimePath); statErr == nil {
			fileState.ModTimeUnix = info.ModTime().Unix()
		}
		fileState.DeletedFromCatalog = false
		fileState.DeletedAtRevision = 0
		fileState.TombstoneSize = 0
		fileState.TombstoneModTimeUnix = 0
		state.Files[path] = fileState
		return saveDockerRuntimeState(statePath, state)
	}
	if readErr != nil && !os.IsNotExist(readErr) {
		return readErr
	}
	fileState.Source = dockerRuntimeFileSourceCatalog
	fileState.Size = int64(len(data))
	if readErr == nil {
		fileState.Size = int64(len(current))
		if info, statErr := os.Stat(runtimePath); statErr == nil {
			fileState.ModTimeUnix = info.ModTime().Unix()
		}
	} else {
		fileState.ModTimeUnix = 0
	}
	fileState.CatalogRevision = state.LastCatalogRevision
	fileState.DeletedFromCatalog = false
	fileState.DeletedAtRevision = 0
	fileState.TombstoneSize = 0
	fileState.TombstoneModTimeUnix = 0
	state.Files[path] = fileState
	return saveDockerRuntimeState(statePath, state)
}

func (m *dockerRuntimeManager) noteSandboxWrite(agentID, projectID, sessionID, path string, size int64) error {
	if m == nil {
		return nil
	}
	view := m.runtimeView(agentID, projectID, sessionID)
	if m.isDirectRuntimeView(context.Background(), view) {
		return nil
	}
	unlock := m.lock(view)
	defer unlock()
	statePath := m.resolver.runtimeStatePath(view)
	runtimePath := filepath.Join(m.resolver.runtimeRoot(view), filepath.FromSlash(path))
	state, _, err := loadDockerRuntimeState(statePath)
	if err != nil {
		return err
	}
	if state == nil {
		state = &dockerRuntimeState{
			ViewKind:   string(view.Kind),
			AgentID:    view.AgentID,
			ProjectID:  view.ProjectID,
			SessionID:  view.SessionID,
			ScopeTuple: runtimeScopeTuple(view),
			Files:      make(map[string]dockerRuntimeFileState),
		}
	}
	fileState := state.Files[path]
	fileState.Source = dockerRuntimeFileSourceSandbox
	fileState.Size = size
	if info, statErr := os.Stat(runtimePath); statErr == nil {
		fileState.Size = info.Size()
		fileState.ModTimeUnix = info.ModTime().Unix()
	} else {
		fileState.ModTimeUnix = 0
	}
	fileState.DeletedFromCatalog = false
	fileState.DeletedAtRevision = 0
	fileState.TombstoneSize = 0
	fileState.TombstoneModTimeUnix = 0
	state.Files[path] = fileState
	return saveDockerRuntimeState(statePath, state)
}

func (m *dockerRuntimeManager) removeRuntimePath(agentID, projectID, sessionID, path string) error {
	if m == nil {
		return nil
	}
	view := m.runtimeView(agentID, projectID, sessionID)
	if m.isDirectRuntimeView(context.Background(), view) {
		return nil
	}
	unlock := m.lock(view)
	defer unlock()
	statePath := m.resolver.runtimeStatePath(view)
	state, _, err := loadDockerRuntimeState(statePath)
	if err != nil {
		return err
	}
	if state == nil {
		return nil
	}
	delete(state.Files, path)
	return saveDockerRuntimeState(statePath, state)
}

func (m *dockerRuntimeManager) clearTombstonesMissingFromSnapshot(agentID, projectID, sessionID string, files map[string][]byte) error {
	if m == nil {
		return nil
	}
	view := m.runtimeView(agentID, projectID, sessionID)
	if m.isDirectRuntimeView(context.Background(), view) {
		return nil
	}
	unlock := m.lock(view)
	defer unlock()

	statePath := m.resolver.runtimeStatePath(view)
	state, _, err := loadDockerRuntimeState(statePath)
	if err != nil || state == nil {
		return err
	}

	changed := false
	for path, fileState := range state.Files {
		if !fileState.DeletedFromCatalog {
			continue
		}
		if _, stillPresent := files[path]; stillPresent {
			continue
		}
		delete(state.Files, path)
		changed = true
	}
	if !changed {
		return nil
	}
	return saveDockerRuntimeState(statePath, state)
}

func (m *dockerRuntimeManager) cleanupRuntime(agentID, projectID, sessionID string) error {
	if m == nil {
		return nil
	}
	view := m.runtimeView(agentID, projectID, sessionID)
	if m.isDirectRuntimeView(context.Background(), view) {
		return nil
	}
	unlock := m.lock(view)
	defer unlock()

	runtimeRoot := m.resolver.runtimeRoot(view)
	statePath := m.resolver.runtimeStatePath(view)
	if err := os.RemoveAll(runtimeRoot); err != nil {
		return err
	}
	if err := os.Remove(statePath); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func (m *dockerRuntimeManager) reconcileRuntimeRoot(ctx context.Context, view workspace2.ViewRef, runtimeRoot, materializedRoot string, rev workspace2.ViewRevision) error {
	revision := rev.Revision
	statePath := m.resolver.runtimeStatePath(view)
	state, missingState, err := loadDockerRuntimeState(statePath)
	if err != nil {
		return err
	}
	runtimeHasFiles, err := runtimeRootHasUserFiles(runtimeRoot)
	if err != nil {
		return err
	}
	fresh := missingState && !runtimeHasFiles
	if state == nil {
		state = &dockerRuntimeState{
			ViewKind:   string(view.Kind),
			AgentID:    view.AgentID,
			ProjectID:  view.ProjectID,
			SessionID:  view.SessionID,
			ScopeTuple: runtimeScopeTuple(view),
			Files:      make(map[string]dockerRuntimeFileState),
		}
	}

	sourceFiles, err := collectRegularFiles(materializedRoot)
	if err != nil {
		return err
	}
	targetFiles, err := collectRegularFiles(runtimeRoot)
	if err != nil {
		return err
	}

	copied := 0
	failed := 0
	for rel, srcInfo := range sourceFiles {
		targetPath := filepath.Join(runtimeRoot, filepath.FromSlash(rel))
		if info, statErr := os.Stat(targetPath); statErr == nil && info.IsDir() {
			if err := moveRuntimeConflict(runtimeRoot, rel); err != nil {
				failed++
				return err
			}
		} else if statErr != nil && !os.IsNotExist(statErr) {
			failed++
			return statErr
		}
		targetInfo, targetExists := targetFiles[rel]
		fileState, hasState := state.Files[rel]
		if !targetExists {
			if err := copyFileAtomically(filepath.Join(materializedRoot, filepath.FromSlash(rel)), targetPath); err != nil {
				failed++
				return err
			}
			copied++
			state.Files[rel] = dockerRuntimeFileState{
				Size:            srcInfo.Size(),
				ModTimeUnix:     srcInfo.ModTime().Unix(),
				CatalogRevision: revision,
				Source:          dockerRuntimeFileSourceCatalog,
			}
			continue
		}
		if targetInfo.IsDir() {
			if err := moveRuntimeConflict(runtimeRoot, rel); err != nil {
				failed++
				return err
			}
			if err := copyFileAtomically(filepath.Join(materializedRoot, filepath.FromSlash(rel)), targetPath); err != nil {
				failed++
				return err
			}
			copied++
			state.Files[rel] = dockerRuntimeFileState{
				Size:            srcInfo.Size(),
				ModTimeUnix:     srcInfo.ModTime().Unix(),
				CatalogRevision: revision,
				Source:          dockerRuntimeFileSourceCatalog,
			}
			continue
		}
		if hasState && fileState.Source == dockerRuntimeFileSourceCatalog && fileState.CatalogRevision == revision && fileState.Size == srcInfo.Size() {
			continue
		}
		if hasState && fileState.Source == dockerRuntimeFileSourceSandbox {
			logx.Warn(ctx, "docker runtime reconcile kept sandbox file over catalog",
				"path", rel,
				"runtime_root", runtimeRoot,
				"state_size", fileState.Size,
				"runtime_size", targetInfo.Size(),
				"catalog_size", srcInfo.Size(),
				"state_mod_time_unix", fileState.ModTimeUnix,
				"runtime_mod_time_unix", targetInfo.ModTime().Unix())
			continue
		}
		if err := copyFileAtomically(filepath.Join(materializedRoot, filepath.FromSlash(rel)), targetPath); err != nil {
			failed++
			return err
		}
		copied++
		state.Files[rel] = dockerRuntimeFileState{
			Size:            srcInfo.Size(),
			ModTimeUnix:     srcInfo.ModTime().Unix(),
			CatalogRevision: revision,
			Source:          dockerRuntimeFileSourceCatalog,
		}
	}

	for rel, targetInfo := range targetFiles {
		if _, ok := sourceFiles[rel]; ok {
			continue
		}
		fileState, hasState := state.Files[rel]
		if fresh || (hasState && fileState.Source == dockerRuntimeFileSourceCatalog && revision > fileState.CatalogRevision) {
			if err := os.Remove(filepath.Join(runtimeRoot, filepath.FromSlash(rel))); err != nil && !os.IsNotExist(err) {
				return err
			}
			state.Files[rel] = dockerRuntimeFileState{
				DeletedFromCatalog:   true,
				DeletedAtRevision:    revision,
				TombstoneSize:        targetInfo.Size(),
				TombstoneModTimeUnix: targetInfo.ModTime().Unix(),
			}
		}
	}

	state.LastCatalogRevision = revision
	state.LastCatalogWatermark = rev.Watermark.UTC()
	state.LastUsedAt = time.Now().UTC()
	logx.Debug(ctx, "docker runtime reconcile complete",
		"view_kind", view.Kind,
		"agent", view.AgentID,
		"project", view.ProjectID,
		"session", view.SessionID,
		"runtime_root", runtimeRoot,
		"source_workspace_root", materializedRoot,
		"revision", revision,
		"watermark", state.LastCatalogWatermark,
		"copied", copied,
		"failed", failed,
		"tracked_files", len(state.Files))
	return saveDockerRuntimeState(statePath, state)
}

func moveRuntimeConflict(runtimeRoot, rel string) error {
	source := filepath.Join(runtimeRoot, filepath.FromSlash(rel))
	conflictDir := filepath.Join(runtimeRoot, ".fastclaw-conflicts")
	if err := os.MkdirAll(conflictDir, 0o755); err != nil {
		return err
	}
	target := filepath.Join(conflictDir, fmt.Sprintf("%d-%s", time.Now().UnixNano(), filepath.Base(rel)))
	return os.Rename(source, target)
}
