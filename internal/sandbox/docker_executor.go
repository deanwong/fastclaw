package sandbox

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/config"
	"github.com/fastclaw-ai/fastclaw/internal/logx"
	workspace2 "github.com/fastclaw-ai/fastclaw/internal/workspace"
)

// DockerExecutor wraps DockerSandbox to implement Executor. The container
// has the user's workspace mounted at /workspace and all tool calls are
// forwarded as docker exec commands.
type DockerExecutor struct {
	sb *DockerSandbox
}

// NewDockerExecutor creates a sandbox Executor backed by a Docker container.
// workspace is the host-side directory to mount (e.g. the user's workspace
// synced from S3, or a tmpdir for ephemeral use).
func NewDockerExecutor(image, workspace string, policy *Policy) (*DockerExecutor, error) {
	sb := NewDockerSandbox(image, workspace, policy)
	if err := sb.Create(); err != nil {
		return nil, fmt.Errorf("create docker sandbox: %w", err)
	}
	return &DockerExecutor{sb: sb}, nil
}

func (d *DockerExecutor) Exec(ctx context.Context, command string, timeout time.Duration) (string, error) {
	execCtx := ctx
	if timeout > 0 {
		var cancel context.CancelFunc
		execCtx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}

	// docker is client/daemon — exec.CommandContext only SIGKILLs the
	// local `docker exec` CLI, which just detaches the attached client;
	// the inner process inside the container keeps running until natural
	// completion. To make timeouts actually take effect *inside* the
	// container, we wrap the user command in `setsid` so it becomes a
	// new session leader, stash its pid (== its pgid) in a marker file,
	// and on cancel run a *separate* `docker exec` that signals the
	// entire process group via `kill -KILL -$pgid`.
	//
	// This replaces the old behavior of force-removing the whole
	// container on cancel, which preserved the workspace bind-mount but
	// nuked any sibling daemons — most painfully camoufox-cli's headless
	// Firefox, which takes ~3 minutes to cold-start through a proxy on
	// the next call. Pgrp-scoped kill leaves the container — and the
	// camoufox daemon, which Python spawned with start_new_session=True
	// so it lives in its own session — alive.
	//
	// Command is passed via env to avoid quoting fights with the inner
	// `sh -c`; eval re-parses it so pipes/redirects/expansions behave
	// the same as if the caller had run `sh -c "$command"` directly.
	marker := randomExecMarker()
	pgidFile := "/tmp/fc-pgid-" + marker
	wrapped := fmt.Sprintf(
		`__FC_PGID=%s __FC_CMD=%s setsid -w sh -c 'echo $$ > "$__FC_PGID"; eval "$__FC_CMD"'`,
		shellQuote(pgidFile), shellQuote(command),
	)

	done := make(chan struct{})
	go func() {
		select {
		case <-execCtx.Done():
			// Best-effort: fire a separate docker exec to kill the pgrp.
			// 5s budget so a stuck `docker exec` here doesn't wedge the
			// caller — if it can't reach the daemon we already lost.
			killCtx, killCancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer killCancel()
			_, _ = d.sb.Exec(killCtx, fmt.Sprintf(
				`pgid=$(cat %s 2>/dev/null); [ -n "$pgid" ] && kill -KILL -"$pgid"; rm -f %s`,
				shellQuote(pgidFile), shellQuote(pgidFile)),
				"")
		case <-done:
		}
	}()
	defer close(done)

	out, err := d.sb.Exec(execCtx, wrapped, "/workspace")
	// On normal exit, the goroutine never fires — clean the marker
	// ourselves. On timeout, the goroutine already rm'd it.
	if execCtx.Err() == nil {
		_, _ = d.sb.Exec(context.Background(),
			fmt.Sprintf("rm -f %s", shellQuote(pgidFile)), "")
	}
	return out, err
}

// randomExecMarker returns 16 hex chars — sufficient to keep parallel
// execs from clobbering each other's pgid files in /tmp.
func randomExecMarker() string {
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "0000000000000000"
	}
	return hex.EncodeToString(buf[:])
}

func (d *DockerExecutor) ReadFile(ctx context.Context, path string) (string, error) {
	return d.sb.Exec(ctx, fmt.Sprintf("cat %s", shellQuote(path)), "/workspace")
}

func (d *DockerExecutor) WriteFile(ctx context.Context, path, content string) (string, error) {
	// Pipe content via stdin instead of argv. Heredoc-in-argv (the previous
	// implementation) sliced bytes into the docker-exec command line, which
	// fails with "fork/exec: invalid argument" the moment content contains
	// a NULL byte — every PNG, audio file, or other binary blob hits this
	// because execve rejects NULs inside argv elements. stdin sidesteps the
	// argv limit entirely.
	cmd := fmt.Sprintf("mkdir -p \"$(dirname %s)\" && cat > %s",
		shellQuote(path), shellQuote(path))
	out, err := d.sb.ExecWithStdin(ctx, cmd, "/workspace", strings.NewReader(content))
	if err != nil {
		return out, err
	}
	return fmt.Sprintf("Written to %s", path), nil
}

func (d *DockerExecutor) ListDir(ctx context.Context, path string) (string, error) {
	return d.sb.Exec(ctx, fmt.Sprintf("ls -la %s", shellQuote(path)), "/workspace")
}

func (d *DockerExecutor) Close() error {
	return d.sb.Close()
}

// SnapshotWorkspace walks the host-side mounted workspace dir (which is
// bind-mounted into the container at /workspace) and returns every
// regular file's bytes keyed by its container-relative path. Used by
// LifecyclePool for flush-on-evict so files the agent created via
// `exec` (not via write_file) still make it to the durable store.
//
// Walking the host dir directly is faster and more reliable than doing
// tar-over-exec: the mount already gives us a POSIX view of the same
// bytes the sandbox sees.
func (d *DockerExecutor) SnapshotWorkspace(ctx context.Context) (map[string][]byte, error) {
	root := d.sb.workspace
	if root == "" {
		return nil, nil
	}
	out := make(map[string][]byte)
	err := filepath.WalkDir(root, func(p string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if errors.Is(walkErr, fs.ErrNotExist) {
				return filepath.SkipAll
			}
			return walkErr
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if entry.IsDir() {
			if rel != "." && shouldSkipWorkspaceSnapshotPath(rel) {
				return filepath.SkipDir
			}
			return nil
		}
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
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		out[rel] = data
		return nil
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	return out, nil
}

// Backend returns "docker" — used by the per-exec log line so operators
// can confirm which provider handled a given tool call.
func (d *DockerExecutor) Backend() string { return "docker" }

// Ensure DockerExecutor satisfies the optional snapshot contract. A compile
// error here would flag any accidental interface drift.
var _ WorkspaceSnapshotter = (*DockerExecutor)(nil)

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

// DockerExecutorPool manages per-(agent,session) DockerExecutor instances.
type DockerExecutorPool struct {
	mu          sync.Mutex
	executors   map[string]*DockerExecutor // key = poolKey(agentID, sessionID)
	createLocks map[string]*sync.Mutex
	image       string
	policy      *Policy
	// workspaceRoot is FASTCLAW_HOME. It is used for skill directories;
	// workspace content is mounted from the catalog materializer.
	workspaceRoot string
	workspace     *workspace2.WorkspaceRuntime
	runtime       *dockerRuntimeManager
}

func (p *DockerExecutorPool) managesWorkspaceHydration() bool { return true }

// poolKey is the composite map key used by the executor pools. Every
// (project, session) pair gets its own slot — including chats that
// belong to the same project — because two project chats running in
// parallel would otherwise share a Python kernel / shell state and
// step on each other. The project mount itself is shared at the FS
// level so siblings stay visible (see pool.Get for the mount logic).
//
// Both empty falls back to the agent-shared sandbox slot for legacy
// callers (admin shell, fixtures).
func poolKey(agentID, projectID, sessionID string) string {
	switch {
	case projectID != "" && sessionID != "":
		return agentID + ":p:" + projectID + ":s:" + sessionID
	case projectID != "":
		return agentID + ":p:" + projectID
	case sessionID != "":
		return agentID + ":s:" + sessionID
	default:
		return agentID
	}
}

// Backend on the pool mirrors DockerExecutor.Backend so the LifecyclePool
// can surface the provider identity without resolving a lazy executor.
func (p *DockerExecutorPool) Backend() string { return "docker" }

// NewDockerExecutorPool creates a pool of Docker-backed executors.
func NewDockerExecutorPool(image, workspaceRoot string, policy *Policy, ws *workspace2.WorkspaceRuntime) *DockerExecutorPool {
	if image == "" {
		image = "thinkany/fastclaw-sandbox:latest"
	}
	return &DockerExecutorPool{
		executors:     make(map[string]*DockerExecutor),
		createLocks:   make(map[string]*sync.Mutex),
		image:         image,
		policy:        policy,
		workspaceRoot: workspaceRoot,
		workspace:     ws,
		runtime:       newDockerRuntimeManager(workspaceRoot, ws),
	}
}

func (p *DockerExecutorPool) SetWorkspace(ws workspace2.Store) {}

func (p *DockerExecutorPool) Get(ctx context.Context, agentID, projectID, sessionID string) (Executor, error) {
	key := poolKey(agentID, projectID, sessionID)
	p.mu.Lock()
	if ex, ok := p.executors[key]; ok {
		p.mu.Unlock()
		if p.runtime != nil {
			view := workspace2.ViewRef{Kind: workspace2.ViewKindAgentTree, AgentID: agentID, ProjectID: projectID, SessionID: sessionID}
			switch {
			case projectID != "" && sessionID != "":
				view.Kind = workspace2.ViewKindProjectTree
			case sessionID != "":
				view.Kind = workspace2.ViewKindSession
			case projectID != "":
				view.Kind = workspace2.ViewKindProjectTree
			}
			if err := p.runtime.reconcileIfStale(ctx, view); err != nil {
				return nil, fmt.Errorf("reconcile docker runtime: %w", err)
			}
		}
		return ex, nil
	}
	createLock := p.createLockForLocked(key)
	p.mu.Unlock()
	createLock.Lock()
	defer createLock.Unlock()

	p.mu.Lock()
	if ex, ok := p.executors[key]; ok {
		p.mu.Unlock()
		if p.runtime != nil {
			view := workspace2.ViewRef{Kind: workspace2.ViewKindAgentTree, AgentID: agentID, ProjectID: projectID, SessionID: sessionID}
			switch {
			case projectID != "" && sessionID != "":
				view.Kind = workspace2.ViewKindProjectTree
			case sessionID != "":
				view.Kind = workspace2.ViewKindSession
			case projectID != "":
				view.Kind = workspace2.ViewKindProjectTree
			}
			if err := p.runtime.reconcileIfStale(ctx, view); err != nil {
				return nil, fmt.Errorf("reconcile docker runtime: %w", err)
			}
		}
		return ex, nil
	}
	p.mu.Unlock()

	// Bind-mount layout. Project chats mount the materialized project
	// root (so siblings show up under /workspace) and cwd into their
	// own subdir, so relative writes default to the chat's files but
	// reads/walks see the whole project. Mirrors the workspace
	// materializer's project/session view semantics:
	//
	//   pid="p", sid="s" → mount projects/p/, workdir /workspace/s/
	//   pid="",  sid="s" → mount sessions/s/,  workdir /workspace
	//   pid="p", sid=""  → mount projects/p/,  workdir /workspace
	//   both empty       → mount agent root,   workdir /workspace
	//
	// Per-chat per-container — even within the same project — so
	// concurrent chats don't share shell state. The shared part is the
	// FS mount, not the container.
	if p.workspace == nil {
		return nil, errors.New("docker sandbox requires workspace runtime")
	}
	workspace := ""
	var workdir string
	view := workspace2.ViewRef{Kind: workspace2.ViewKindAgentTree, AgentID: agentID, ProjectID: projectID, SessionID: sessionID}
	switch {
	case projectID != "" && sessionID != "":
		view.Kind = workspace2.ViewKindProjectTree
	case sessionID != "":
		view.Kind = workspace2.ViewKindSession
	}
	root, revision, err := p.runtime.prepareRuntime(ctx, view)
	if err != nil {
		return nil, fmt.Errorf("prepare docker runtime: %w", err)
	}
	workspace = root
	runtimeWorkdir := ""
	if projectID != "" && sessionID != "" {
		runtimeWorkdir, err = p.runtime.runtimeWorkdir(ctx, view)
		if err != nil {
			return nil, fmt.Errorf("resolve docker runtime workdir: %w", err)
		}
	}
	switch {
	case projectID != "" && sessionID != "":
		workdir = "/workspace/" + runtimeWorkdir
	case projectID != "":
	case sessionID != "":
	}
	if projectID != "" && sessionID != "" {
		if err := os.MkdirAll(filepath.Join(workspace, runtimeWorkdir), 0o755); err != nil {
			return nil, fmt.Errorf("create chat workspace subdir: %w", err)
		}
	}
	if err := os.MkdirAll(workspace, 0o755); err != nil {
		return nil, fmt.Errorf("create workspace dir %s: %w", workspace, err)
	}

	// Build the sandbox by hand so we can wire skill mounts BEFORE
	// Create() bakes the docker run args. Constructing through
	// NewDockerExecutor would call Create immediately on a sandbox
	// that hasn't been told about skill dirs.
	sb := NewDockerSandbox(p.image, workspace, p.policy)
	sb.SetLabels(map[string]string{
		"fastclaw.agent_id":   agentID,
		"fastclaw.session_id": sessionID,
	})
	if workdir != "" {
		sb.SetWorkdir(workdir)
	}
	sb.SetSkillDirs(skillDirsForAgent(p.workspaceRoot, agentID))
	sb.SetDisabledSkills(disabledSkillsFromContext(ctx))
	if env := ProvisionEnvFromContext(ctx); len(env) > 0 {
		sb.SetEnv(env)
	}
	// Bind-mount the chatter's per-user skills host dir into the
	// sandbox at the path `npx skills add -g -y` writes to, so any
	// skill the agent installs mid-chat lands on host disk and is
	// visible to the next LoadSkills scan. UserID flows in via ctx
	// (set by HandleMessage / HandleMessageStream); empty just skips
	// the mount, which is the right fallback for non-chat callers.
	if uid := UserIDFromContext(ctx); uid != "" {
		if dir, err := config.UserSkillsDir(uid); err == nil {
			sb.SetUserSkillsHostDir(dir)
		}
	}
	if err := sb.CreateContext(ctx); err != nil {
		return nil, fmt.Errorf("create docker sandbox: %w", err)
	}
	logFields := []any{
		"view_kind", view.Kind,
		"agent", agentID,
		"project", projectID,
		"session", sessionID,
		"runtime_root", workspace,
		"materialized_revision", revision,
		"workdir", workdir,
	}
	if _, err := sb.Exec(ctx, `set -e
probe_dir=/workspace/.fastclaw-probe
probe_file="$probe_dir/write-test"
mkdir -p "$probe_dir"
printf ok > "$probe_file"
test "$(cat "$probe_file")" = ok
rm -f "$probe_file"
rmdir "$probe_dir" 2>/dev/null || true`, ""); err != nil {
		logx.Warn(ctx, "docker sandbox workspace probe failed", append(logFields, "error", err)...)
		_ = sb.Close()
		return nil, fmt.Errorf("probe docker workspace: %w", err)
	}
	logx.Info(ctx, "docker sandbox workspace probe complete", logFields...)
	ex := &DockerExecutor{sb: sb}
	p.mu.Lock()
	p.executors[key] = ex
	p.mu.Unlock()
	return ex, nil
}

func (p *DockerExecutorPool) createLockForLocked(key string) *sync.Mutex {
	lock := p.createLocks[key]
	if lock == nil {
		lock = &sync.Mutex{}
		p.createLocks[key] = lock
	}
	return lock
}

func (p *DockerExecutorPool) Release(agentID, projectID, sessionID string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	key := poolKey(agentID, projectID, sessionID)
	if ex, ok := p.executors[key]; ok {
		delete(p.executors, key)
		closeErr := ex.Close()
		return closeErr
	}
	return nil
}

type DockerOrphanSweepResult struct {
	Scanned       int
	Removed       int
	SkippedLive   int
	SkippedRecent int
	Errors        int
}

func (p *DockerExecutorPool) RemoveOrphanContainers(ctx context.Context, ttl time.Duration) DockerOrphanSweepResult {
	result := DockerOrphanSweepResult{}
	if ttl <= 0 {
		return result
	}
	containers, err := inspectFastclawSandboxContainers(ctx)
	if err != nil {
		result.Errors++
		logx.Warn(ctx, "docker sandbox orphan scan failed", "error", err)
		return result
	}
	live := p.liveContainerIDs()
	now := time.Now()
	for _, container := range containers {
		id := strings.TrimSpace(container.ID)
		if id == "" {
			continue
		}
		result.Scanned++
		if live[id] {
			result.SkippedLive++
			continue
		}
		createdAt, err := time.Parse(time.RFC3339Nano, container.Created)
		if err != nil {
			result.Errors++
			logx.Warn(ctx, "docker sandbox orphan created time parse failed",
				"container_id", id,
				"name", strings.TrimPrefix(container.Name, "/"),
				"agent", container.Config.Labels["fastclaw.agent_id"],
				"session", container.Config.Labels["fastclaw.session_id"],
				"created", container.Created,
				"error", err)
			continue
		}
		if now.Sub(createdAt) < ttl {
			result.SkippedRecent++
			continue
		}
		out, rmErr := exec.CommandContext(ctx, "docker", "rm", "-f", id).CombinedOutput()
		name := strings.TrimPrefix(container.Name, "/")
		if rmErr != nil {
			result.Errors++
			logx.Warn(ctx, "docker sandbox orphan remove failed",
				"container_id", id,
				"name", name,
				"agent", container.Config.Labels["fastclaw.agent_id"],
				"session", container.Config.Labels["fastclaw.session_id"],
				"age", now.Sub(createdAt),
				"ttl", ttl,
				"error", rmErr,
				"output", strings.TrimSpace(string(out)))
			continue
		}
		result.Removed++
		logx.Info(ctx, "docker sandbox orphan removed",
			"container_id", id,
			"name", name,
			"agent", container.Config.Labels["fastclaw.agent_id"],
			"session", container.Config.Labels["fastclaw.session_id"],
			"age", now.Sub(createdAt),
			"ttl", ttl,
			"output", strings.TrimSpace(string(out)))
	}
	return result
}

func (p *DockerExecutorPool) liveContainerIDs() map[string]bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make(map[string]bool, len(p.executors))
	for _, ex := range p.executors {
		if ex == nil || ex.sb == nil {
			continue
		}
		if id := ex.sb.ContainerID(); id != "" {
			out[id] = true
		}
	}
	return out
}

func (p *DockerExecutorPool) CloseAll() {
	p.mu.Lock()
	defer p.mu.Unlock()
	slog.Info("docker executor pool close_all start", "live_executors", len(p.executors))
	for k, ex := range p.executors {
		_ = ex.Close()
		delete(p.executors, k)
	}
	slog.Info("docker executor pool close_all complete", "closed_executors", len(p.executors))
}

// Ensure interfaces are satisfied.
var (
	_ Executor     = (*DockerExecutor)(nil)
	_ ExecutorPool = (*DockerExecutorPool)(nil)
)
