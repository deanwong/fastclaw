package sandbox

import (
	"context"
	"crypto/sha256"
	"encoding/base32"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	workspace2 "github.com/fastclaw-ai/fastclaw/internal/workspace"
)

const envFastclawWorkspaceRuntimeRoot = "FASTCLAW_WORKSPACE_RUNTIME_ROOT"

type dockerRevisionStore interface {
	CurrentViewRevision(ctx context.Context, agentID, projectID, sessionID string) (workspace2.ViewRevision, error)
}

type dockerRuntimeFileSource uint8

const (
	dockerRuntimeFileSourceUnknown dockerRuntimeFileSource = iota
	dockerRuntimeFileSourceCatalog
	dockerRuntimeFileSourceSandbox
)

type dockerRuntimeFileState struct {
	Size                 int64                   `json:"size"`
	ModTimeUnix          int64                   `json:"mod_time_unix"`
	CatalogRevision      int64                   `json:"catalog_revision"`
	Source               dockerRuntimeFileSource `json:"source"`
	DeletedFromCatalog   bool                    `json:"deleted_from_catalog"`
	DeletedAtRevision    int64                   `json:"deleted_at_revision"`
	TombstoneSize        int64                   `json:"tombstone_size"`
	TombstoneModTimeUnix int64                   `json:"tombstone_mod_time_unix"`
}

type dockerRuntimeState struct {
	ViewKind             string                            `json:"view_kind"`
	AgentID              string                            `json:"agent_id"`
	ProjectID            string                            `json:"project_id"`
	SessionID            string                            `json:"session_id"`
	ScopeTuple           string                            `json:"scope_tuple"`
	LastCatalogRevision  int64                             `json:"last_catalog_revision"`
	LastCatalogWatermark time.Time                         `json:"last_catalog_watermark"`
	LastUsedAt           time.Time                         `json:"last_used_at"`
	LastSnapshotSyncAt   time.Time                         `json:"last_snapshot_sync_at"`
	LastSyncError        string                            `json:"last_sync_error,omitempty"`
	Files                map[string]dockerRuntimeFileState `json:"files"`
}

func (s *dockerRuntimeState) viewRef() workspace2.ViewRef {
	if s == nil {
		return workspace2.ViewRef{}
	}
	return workspace2.ViewRef{
		Kind:      workspace2.ViewKind(s.ViewKind),
		AgentID:   s.AgentID,
		ProjectID: s.ProjectID,
		SessionID: s.SessionID,
	}
}

type dockerRuntimeResolver struct {
	root string
}

func newDockerRuntimeResolver(home string) dockerRuntimeResolver {
	root := strings.TrimSpace(os.Getenv(envFastclawWorkspaceRuntimeRoot))
	if root == "" {
		root = filepath.Join(home, "workspace-runtime")
	}
	return dockerRuntimeResolver{root: root}
}

func (r dockerRuntimeResolver) runtimeRoot(view workspace2.ViewRef) string {
	parts := append([]string{r.root, "docker"}, runtimeRelativePath(view)...)
	return filepath.Join(parts...)
}

func (r dockerRuntimeResolver) ownsRuntimeRoot(path string) bool {
	root := cleanPath(filepath.Join(r.root, "docker"))
	target := cleanPath(path)
	return target != "" && (target == root || strings.HasPrefix(target, root+string(filepath.Separator)))
}

func (r dockerRuntimeResolver) runtimeStatePath(view workspace2.ViewRef) string {
	return filepath.Join(r.root, "state", "docker", runtimeScopeKey(view))
}

func (r dockerRuntimeResolver) runtimeLockPath(view workspace2.ViewRef) string {
	return filepath.Join(r.root, "state", "docker", "locks", runtimeScopeHash(view)+".lock")
}

func (r dockerRuntimeResolver) ensureParents(view workspace2.ViewRef) error {
	if err := os.MkdirAll(filepath.Dir(r.runtimeStatePath(view)), 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(r.runtimeLockPath(view)), 0o755); err != nil {
		return err
	}
	return os.MkdirAll(filepath.Dir(r.runtimeRoot(view)), 0o755)
}

func runtimeRelativePath(view workspace2.ViewRef) []string {
	switch view.Kind {
	case workspace2.ViewKindProjectTree:
		if view.SessionID != "" {
			return []string{string(view.Kind), view.AgentID, view.ProjectID, view.SessionID}
		}
		return []string{string(view.Kind), view.AgentID, view.ProjectID}
	case workspace2.ViewKindSession:
		return []string{string(view.Kind), view.AgentID, view.SessionID}
	default:
		return []string{string(view.Kind), view.AgentID}
	}
}

func runtimeScopeTuple(view workspace2.ViewRef) string {
	projectID := view.ProjectID
	sessionID := view.SessionID
	if projectID == "" {
		projectID = "_"
	}
	if sessionID == "" {
		sessionID = "_"
	}
	return fmt.Sprintf("%s/%s/%s/%s", view.Kind, view.AgentID, projectID, sessionID)
}

func runtimeScopeKey(view workspace2.ViewRef) string {
	return runtimeScopeHash(view) + ".json"
}

func runtimeScopeHash(view workspace2.ViewRef) string {
	sum := sha256.Sum256([]byte(runtimeScopeTuple(view)))
	return strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(sum[:]))
}

func loadDockerRuntimeState(path string) (*dockerRuntimeState, bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, true, nil
		}
		return nil, false, err
	}
	var state dockerRuntimeState
	if err := json.Unmarshal(data, &state); err != nil {
		return nil, false, fmt.Errorf("read docker runtime state %s: %w", path, err)
	}
	if state.Files == nil {
		state.Files = make(map[string]dockerRuntimeFileState)
	}
	return &state, false, nil
}

func runtimeRootHasUserFiles(root string) (bool, error) {
	files, err := collectRegularFiles(root)
	if err != nil {
		return false, err
	}
	return len(files) > 0, nil
}

func saveDockerRuntimeState(path string, state *dockerRuntimeState) error {
	if state == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func updateDockerRuntimeState(path string, fn func(*dockerRuntimeState)) error {
	state, _, err := loadDockerRuntimeState(path)
	if err != nil {
		return err
	}
	if state == nil {
		return nil
	}
	fn(state)
	return saveDockerRuntimeState(path, state)
}

func collectRegularFiles(root string) (map[string]os.FileInfo, error) {
	files := make(map[string]os.FileInfo)
	if _, err := os.Stat(root); err != nil {
		if os.IsNotExist(err) {
			return files, nil
		}
		return nil, err
	}
	err := filepath.Walk(root, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if info.IsDir() {
			if rel != "." && (workspace2.IsRuntimeOnlyPath(rel) || strings.HasPrefix(rel, ".fastclaw-conflicts/")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		if !workspace2.ShouldPersistPathToCatalog(rel) || strings.HasPrefix(rel, ".fastclaw-conflicts/") {
			return nil
		}
		files[rel] = info
		return nil
	})
	return files, err
}

func copyFileAtomically(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}
