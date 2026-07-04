package sandbox

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/logx"
	"github.com/fastclaw-ai/fastclaw/internal/workspace"
)

// bytesReader wraps a byte slice as an io.Reader — inlined helper so flush
// code doesn't clutter with bytes.NewReader calls.
func bytesReader(b []byte) io.Reader { return bytes.NewReader(b) }

// LifecyclePool wraps any ExecutorPool with two knobs that matter for cost
// in multi-tenant cloud deployments:
//
//  1. Lazy creation — sandboxes aren't spun up until the first tool call.
//     An agent that just chats (no exec/read_file/write_file) never starts
//     one, so idle users pay nothing for sandbox compute.
//  2. Idle eviction — a background sweeper Release()s sandboxes that have
//     been unused for IdleTTL. The next call recreates them; in the
//     meantime nothing is running.
//
// Backend-agnostic: works with DockerExecutorPool, E2B, or any future
// implementation. The inner pool still handles the actual create/destroy.
type LifecyclePool struct {
	inner   ExecutorPool
	idleTTL time.Duration
	sweep   time.Duration

	mu sync.Mutex
	// These maps are keyed on poolKey(agentID, projectID, sessionID) so
	// per-scope sandboxes are tracked independently. lastUsed drives idle
	// eviction; hydratedAt tracks the workspace.Store watermark copied into
	// this sandbox (drops on eviction so the next lazy-creation re-hydrates
	// from the durable store).
	lastUsed   map[string]time.Time
	hydratedAt map[string]time.Time
	discarded  map[string]time.Time
	// scopes maps the same composite key back to (agentID, sessionID) so
	// flush + release paths can talk to the right workspace scope without
	// re-parsing the key.
	scopes map[string]sandboxScope

	// workspace is the optional blob store that bootstraps /workspace on
	// sandbox creation. When nil, sandboxes start empty and rely on
	// write_file tool calls (which already write through workspace.Store)
	// to produce files the agent later reads via read_file.
	workspace workspace.Store
	syncLocks sync.Map // map[poolKey]*sync.Mutex
	runtime   *dockerRuntimeManager
	gcWorker  *dockerRuntimeGCWorker

	stopCh chan struct{}
	done   chan struct{}
}

// sandboxScope is the (agentID, projectID, sessionID) tuple a sandbox
// belongs to. Stored alongside the composite map key so lifecycle code
// can call back into ExecutorPool.Get/Release with the right scope
// without re-parsing.
type sandboxScope struct {
	agentID   string
	projectID string
	sessionID string
	// mode is the owning project's workspace mode, captured from ctx at
	// Get time so flush paths that run off context.Background() (idle
	// eviction) still know how to scope catalog writes. Empty for loose
	// sessions / non-project scopes.
	mode                  string
	disabledSkills        map[string]bool
	provisionEnv          map[string]string
	provisionEnvResolvers []ProvisionEnvResolver
}

// storeScope resolves the mode-aware (projectID, sessionID) the durable
// workspace.Store should be keyed on. In shared mode a project session
// collapses onto the project root, so catalog writes/reads land in the
// same shared files the sandbox mount exposes at /workspace. Isolated
// mode keeps the per-session subspace. Non-project scopes pass through
// unchanged.
func (sc sandboxScope) storeScope() (projectID, sessionID string) {
	ws := workspace.ResolveWorkspace(sc.agentID, sc.projectID, sc.sessionID, sc.mode).WriteScope
	return ws.ProjectID, ws.SessionID
}

// NewLifecyclePool wraps inner with idle tracking. idleTTL=0 disables
// eviction (everything stays alive); sweep=0 uses a sensible default.
func NewLifecyclePool(inner ExecutorPool, idleTTL, sweep time.Duration) *LifecyclePool {
	if sweep <= 0 {
		sweep = 30 * time.Second
	}
	return &LifecyclePool{
		inner:      inner,
		idleTTL:    idleTTL,
		sweep:      sweep,
		lastUsed:   make(map[string]time.Time),
		hydratedAt: make(map[string]time.Time),
		discarded:  make(map[string]time.Time),
		scopes:     make(map[string]sandboxScope),
		stopCh:     make(chan struct{}),
		done:       make(chan struct{}),
	}
}

// SetWorkspace installs the durable blob store used to bootstrap each
// sandbox on first tool call. Pass nil to disable hydrate (sandboxes start
// with empty /workspace).
//
// Pools that hydrate themselves at create time (E2B uses one tar+exec
// round-trip for skills + workspace; see E2BExecutorPool.Get → Hydrate)
// receive the same store via SetWorkspace on the inner pool so they
// have a chance to fold it into the bulk upload — that's much faster
// and more reliable than the per-file fallback we still keep here for
// docker.
func (p *LifecyclePool) SetWorkspace(ws workspace.Store) {
	p.workspace = ws
	if sw, ok := p.inner.(workspaceAware); ok {
		sw.SetWorkspace(ws)
	}
	if pool, ok := p.inner.(*DockerExecutorPool); ok {
		p.runtime = pool.runtime
		p.gcWorker = newDockerRuntimeGCWorker(pool.runtime)
	}
}

// workspaceAware is implemented by inner pools that fold workspace
// hydration into their own create-time bulk upload (so LifecyclePool
// shouldn't double-hydrate via the per-file path).
type workspaceAware interface {
	SetWorkspace(ws workspace.Store)
}

type runtimeManagedWorkspace interface {
	managesWorkspaceHydration() bool
}

type syncSnapshotResult struct {
	Attempted bool
	Written   int
	Deleted   int
	Err       error
}

const postExecSnapshotSyncTimeout = 120 * time.Second
const defaultDockerSandboxOrphanTTL = 30 * time.Minute

// Start the idle sweep goroutine. Safe to call multiple times; only the
// first start actually kicks off the loop.
func (p *LifecyclePool) Start() {
	if p.gcWorker != nil {
		p.gcWorker.Start()
	}
	if p.idleTTL <= 0 && p.dockerPool() == nil {
		close(p.done) // no lifecycle sweeper; GC, if enabled, owns its own goroutine.
		return
	}
	go p.loop()
}

func (p *LifecyclePool) loop() {
	defer close(p.done)
	t := time.NewTicker(p.sweep)
	defer t.Stop()
	for {
		select {
		case <-p.stopCh:
			return
		case <-t.C:
			p.evictIdle()
			p.evictDockerOrphans()
		}
	}
}

// evictIdle scans lastUsed and Release()s anything older than idleTTL.
// Held per-iteration lock; Release may be slow (destroys a container), so
// we release the map lock before the actual teardown to avoid blocking new
// Get()s on other agents.
func (p *LifecyclePool) evictIdle() {
	if p.idleTTL <= 0 {
		return
	}
	cutoff := time.Now().Add(-p.idleTTL)
	p.mu.Lock()
	toEvict := make([]sandboxScope, 0)
	for k, t := range p.lastUsed {
		if t.Before(cutoff) {
			toEvict = append(toEvict, p.scopes[k])
		}
	}
	// Remove from maps under lock so a racing Get doesn't mistake an
	// evicted sandbox for a live one. Clear hydrated too so the next
	// lazy-creation re-syncs from the workspace store.
	for _, sc := range toEvict {
		k := poolKey(sc.agentID, sc.projectID, sc.sessionID)
		delete(p.lastUsed, k)
		delete(p.hydratedAt, k)
		delete(p.discarded, k)
		delete(p.scopes, k)
	}
	p.mu.Unlock()

	for _, sc := range toEvict {
		// Best-effort flush: if the executor implements
		// WorkspaceSnapshotter and we have a workspace store, upload
		// anything the sandbox wrote (that wasn't already written via
		// write_file) before destroying it.
		p.flushIfSupported(sc)

		if err := p.inner.Release(sc.agentID, sc.projectID, sc.sessionID); err != nil {
			slog.Warn("sandbox evict failed", "agent", sc.agentID, "session", sc.sessionID, "error", err)
			continue
		}
		slog.Info("sandbox evicted (idle)", "agent", sc.agentID, "session", sc.sessionID, "idleTTL", p.idleTTL)
	}
}

func (p *LifecyclePool) evictDockerOrphans() {
	pool := p.dockerPool()
	if pool == nil {
		return
	}
	ttl := p.idleTTL
	if ttl <= 0 {
		ttl = defaultDockerSandboxOrphanTTL
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	result := pool.RemoveOrphanContainers(ctx, ttl)
	if result.Scanned > 0 || result.Removed > 0 || result.Errors > 0 {
		logx.Info(ctx, "docker sandbox orphan sweep complete",
			"scanned", result.Scanned,
			"removed", result.Removed,
			"skipped_live", result.SkippedLive,
			"skipped_recent", result.SkippedRecent,
			"errors", result.Errors,
			"ttl", ttl)
	}
}

func (p *LifecyclePool) dockerPool() *DockerExecutorPool {
	pool, _ := p.inner.(*DockerExecutorPool)
	return pool
}

// flushIfSupported snapshots the sandbox workspace and uploads anything
// that isn't already in the durable store. Skips silently when the backend
// doesn't implement WorkspaceSnapshotter (docker is the only current
// implementer besides E2B) or when no workspace.Store is configured.
func (p *LifecyclePool) flushIfSupported(sc sandboxScope) {
	if p.workspace == nil {
		return
	}
	ctx := WithProjectWorkspaceMode(context.Background(), sc.mode)
	ex, err := p.inner.Get(ctx, sc.agentID, sc.projectID, sc.sessionID)
	if err != nil {
		return
	}
	p.syncSnapshot(ctx, sc, ex, "evict", true)
}

// syncSnapshot does the actual snapshot+diff+Put+Delete work. Pulled out of
// flushIfSupported so post-exec sync (lazyExecutor.Exec) can reuse it
// without re-fetching the executor through the inner pool. `cause` is a
// log tag so we can tell evict-flushes from per-exec syncs in slog.
//
// allowDelete is deliberately false after a failed exec. In that state the
// sandbox may be missing files because hydrate has not caught up yet, or the
// command failed before it could observe the expected path. Treating a missing
// snapshot entry as a user delete would erase the durable catalog record for a
// file the user just uploaded.
func (p *LifecyclePool) syncSnapshot(ctx context.Context, sc sandboxScope, ex Executor, cause string, allowDelete bool) syncSnapshotResult {
	result := syncSnapshotResult{}
	if p.workspace == nil {
		return result
	}
	unlock := p.lockWorkspaceSync(sc)
	defer unlock()
	snapper, ok := ex.(WorkspaceSnapshotter)
	if !ok {
		return result
	}
	result.Attempted = true
	defer func() {
		if p.runtime != nil {
			_ = p.runtime.markSnapshotSync(sc.agentID, sc.projectID, sc.sessionID, time.Now(), result.Err)
		}
	}()
	// Durable catalog ops are keyed on the mode-aware scope: in shared
	// mode a project session collapses onto the project root, so files
	// the agent wrote at /workspace (project root) sync back to the
	// shared files rather than a phantom projects/<pid>/<sid>/ subspace.
	storeProjectID, storeSessionID := sc.storeScope()
	existing, runtimeOnlyDeleted, listErr := p.cleanupRuntimeOnlyCatalogPaths(ctx, sc, cause)
	result.Deleted += runtimeOnlyDeleted
	if listErr != nil {
		if result.Err == nil {
			result.Err = listErr
		}
	} else if runtimeOnlyDeleted > 0 {
		logx.Info(ctx, "sandbox sync: removed runtime-only files from catalog", "agent", sc.agentID, "session", sc.sessionID, "cause", cause, "files", runtimeOnlyDeleted)
	}

	files, err := snapper.SnapshotWorkspace(ctx)
	if err != nil {
		logx.Warn(ctx, "sandbox sync: snapshot failed", "agent", sc.agentID, "session", sc.sessionID, "cause", cause, "error", err)
		if result.Err == nil {
			result.Err = err
		}
		return result
	}
	for path := range files {
		if !workspace.ShouldPersistPathToCatalog(path) {
			delete(files, path)
		}
	}
	if p.runtime != nil {
		if err := p.runtime.clearTombstonesMissingFromSnapshot(sc.agentID, sc.projectID, sc.sessionID, files); err != nil {
			logx.Warn(ctx, "sandbox sync: clear tombstones failed", "agent", sc.agentID, "session", sc.sessionID, "cause", cause, "error", err)
			result.Err = err
			return result
		}
	}

	// --- upsert new / changed files ---
	written := 0
	for path, data := range files {
		if p.runtime != nil {
			if _, ok, err := p.runtime.tombstoneFor(sc.agentID, sc.projectID, sc.sessionID, path); err == nil && ok {
				continue
			}
		}
		// Skip files that the store already has with identical size —
		// avoids rewriting every file every sync when nothing changed.
		// Content equality would be stricter but requires a full
		// round-trip per file; size is usually enough.
		if info, err := p.workspace.Stat(ctx, sc.agentID, storeProjectID, storeSessionID, path); err == nil && info.Size == int64(len(data)) {
			needsUpload := false
			if p.runtime != nil {
				var runtimeErr error
				needsUpload, runtimeErr = p.runtime.runtimeFileNeedsCatalogUpload(sc.agentID, sc.projectID, sc.sessionID, path, int64(len(data)))
				if runtimeErr != nil {
					logx.Warn(ctx, "sandbox sync: runtime state check failed", "agent", sc.agentID, "session", sc.sessionID, "cause", cause, "path", path, "error", runtimeErr)
				}
			}
			if !needsUpload {
				continue
			}
		}
		if err := p.workspace.Put(ctx, sc.agentID, storeProjectID, storeSessionID, path, bytesReader(data), int64(len(data)), ""); err != nil {
			logx.Warn(ctx, "sandbox sync: put failed", "agent", sc.agentID, "session", sc.sessionID, "cause", cause, "path", path, "error", err)
			if result.Err == nil {
				result.Err = err
			}
			continue
		}
		if p.runtime != nil {
			_ = p.runtime.markCatalogSynced(sc.agentID, sc.projectID, sc.sessionID, path, data)
		}
		written++
	}
	result.Written = written

	// --- delete catalog entries for files removed from the sandbox ---
	// SnapshotWorkspace only returns files that currently exist. Any
	// catalog record whose path is absent from the snapshot was deleted
	// inside the sandbox (e.g. `rm /workspace/my-docs/space-facts.md`).
	// Without this step the workspace panel shows ghost entries forever.
	if allowDelete {
		if listErr == nil {
			for _, obj := range existing {
				if _, stillPresent := files[obj.Path]; !stillPresent {
					if !p.catalogFileSafeToDelete(sc, obj) {
						logx.Warn(ctx, "sandbox sync: skipped deleting file outside sandbox hydrate watermark", "agent", sc.agentID, "session", sc.sessionID, "cause", cause, "path", obj.Path, "mod_time", obj.ModTime)
						continue
					}
					if err := p.workspace.Delete(ctx, sc.agentID, storeProjectID, storeSessionID, obj.Path); err != nil {
						logx.Warn(ctx, "sandbox sync: delete failed", "agent", sc.agentID, "session", sc.sessionID, "cause", cause, "path", obj.Path, "error", err)
						if result.Err == nil {
							result.Err = err
						}
						continue
					}
					if p.runtime != nil {
						_ = p.runtime.removeRuntimePath(sc.agentID, sc.projectID, sc.sessionID, obj.Path)
					}
					result.Deleted++
				}
			}
			if result.Deleted > 0 {
				logx.Info(ctx, "sandbox sync: removed deleted files from catalog", "agent", sc.agentID, "session", sc.sessionID, "cause", cause, "files", result.Deleted)
			}
		} else if result.Err == nil {
			result.Err = listErr
		}
	} else {
		deleted := 0
		if listErr == nil {
			for _, obj := range existing {
				if _, stillPresent := files[obj.Path]; !stillPresent {
					deleted++
				}
			}
		}
		if deleted > 0 {
			logx.Warn(ctx, "sandbox sync: skipped catalog delete after failed exec", "agent", sc.agentID, "session", sc.sessionID, "cause", cause, "files", deleted)
		}
	}

	if written > 0 {
		logx.Info(ctx, "sandbox synced to workspace store", "agent", sc.agentID, "session", sc.sessionID, "cause", cause, "files", written)
	}
	return result
}

func (p *LifecyclePool) cleanupRuntimeOnlyCatalogPaths(ctx context.Context, sc sandboxScope, cause string) ([]workspace.ObjectInfo, int, error) {
	storeProjectID, storeSessionID := sc.storeScope()
	existing, listErr := p.workspace.List(ctx, sc.agentID, storeProjectID, storeSessionID)
	if listErr != nil {
		return nil, 0, listErr
	}
	persisted := existing[:0]
	deleted := 0
	for _, obj := range existing {
		if workspace.ShouldPersistPathToCatalog(obj.Path) {
			persisted = append(persisted, obj)
			continue
		}
		if err := p.workspace.Delete(ctx, sc.agentID, storeProjectID, storeSessionID, obj.Path); err != nil {
			logx.Warn(ctx, "sandbox sync: delete runtime-only catalog path failed", "agent", sc.agentID, "session", sc.sessionID, "cause", cause, "path", obj.Path, "error", err)
			return persisted, deleted, err
		}
		if p.runtime != nil {
			_ = p.runtime.removeRuntimePath(sc.agentID, sc.projectID, sc.sessionID, obj.Path)
		}
		deleted++
	}
	return persisted, deleted, nil
}

// Get returns a lazy proxy: tool calls on it will fetch the underlying
// executor from the inner pool on demand (creating a new sandbox if
// needed) and tick the last-used timestamp.
//
// Contract matches ExecutorPool.Get so LifecyclePool is a drop-in wrapper.
func (p *LifecyclePool) Get(ctx context.Context, agentID, projectID, sessionID string) (Executor, error) {
	return &lazyExecutor{pool: p, scope: sandboxScope{
		agentID:               agentID,
		projectID:             projectID,
		sessionID:             sessionID,
		mode:                  ProjectWorkspaceModeFromContext(ctx),
		disabledSkills:        cloneDisabledSkills(disabledSkillsFromContext(ctx)),
		provisionEnv:          cloneEnv(provisionEnvValue(ctx)),
		provisionEnvResolvers: provisionEnvResolvers(ctx),
	}}, nil
}

// Release forwards to the inner pool and drops the lastUsed entry. Useful
// for explicit teardown (agent deletion) — normal flow relies on idle
// eviction.
func (p *LifecyclePool) Release(agentID, projectID, sessionID string) error {
	k := poolKey(agentID, projectID, sessionID)
	p.mu.Lock()
	sc, ok := p.scopes[k]
	p.mu.Unlock()
	if ok {
		p.flushIfSupported(sc)
	}
	p.mu.Lock()
	delete(p.lastUsed, k)
	delete(p.hydratedAt, k)
	delete(p.discarded, k)
	delete(p.scopes, k)
	p.mu.Unlock()
	return p.inner.Release(agentID, projectID, sessionID)
}

// Discard tears down a sandbox after a cancelling event without trying to
// snapshot it first. Stop/timeout paths use this to avoid creating a lazy
// remote sandbox solely to flush a turn that was already cancelled.
func (p *LifecyclePool) Discard(agentID, projectID, sessionID string) error {
	k := poolKey(agentID, projectID, sessionID)
	p.mu.Lock()
	delete(p.lastUsed, k)
	delete(p.hydratedAt, k)
	p.discarded[k] = time.Now()
	delete(p.scopes, k)
	p.mu.Unlock()
	return p.inner.Release(agentID, projectID, sessionID)
}

// CloseAll stops the sweeper and tears down every live sandbox. Called on
// gateway shutdown; skipping this would leak E2B instances that cost money
// until their max-TTL expires.
func (p *LifecyclePool) CloseAll() {
	select {
	case <-p.stopCh:
		// already stopped
	default:
		close(p.stopCh)
	}
	<-p.done
	if p.gcWorker != nil {
		p.gcWorker.Stop()
	}
	p.mu.Lock()
	scopes := make([]sandboxScope, 0, len(p.scopes))
	for _, sc := range p.scopes {
		scopes = append(scopes, sc)
	}
	p.mu.Unlock()
	slog.Info("sandbox lifecycle close_all start",
		"backend", p.inner.Backend(),
		"tracked_scopes", len(scopes),
		"idle_ttl", p.idleTTL,
	)
	for _, sc := range scopes {
		p.flushIfSupported(sc)
	}
	p.inner.CloseAll()
	p.mu.Lock()
	p.lastUsed = make(map[string]time.Time)
	p.hydratedAt = make(map[string]time.Time)
	p.discarded = make(map[string]time.Time)
	p.scopes = make(map[string]sandboxScope)
	p.mu.Unlock()
	slog.Info("sandbox lifecycle close_all complete",
		"backend", p.inner.Backend(),
		"closed_scopes", len(scopes),
	)
}

// getInner fetches the underlying Executor, creating on first call. Separate
// from Get() so lazyExecutor can update lastUsed each time. It also keeps the
// live sandbox's /workspace aligned with the durable workspace.Store: the
// first call hydrates the sandbox, and later calls re-hydrate when the store's
// newest file ModTime moves past the last hydrate watermark.
func (p *LifecyclePool) getInner(ctx context.Context, sc sandboxScope) (Executor, error) {
	k := poolKey(sc.agentID, sc.projectID, sc.sessionID)
	p.mu.Lock()
	lastHydrated, hasHydrated := p.hydratedAt[k]
	discardedAt, wasDiscarded := p.discarded[k]
	p.lastUsed[k] = time.Now()
	p.scopes[k] = sc
	p.mu.Unlock()

	if wasDiscarded {
		if err := lazyExecutorContextErr(ctx); err != nil {
			p.mu.Lock()
			delete(p.lastUsed, k)
			delete(p.scopes, k)
			p.mu.Unlock()
			logx.Info(ctx, "sandbox lazy create skipped after discard",
				"agent", sc.agentID,
				"project", sc.projectID,
				"session", sc.sessionID,
				"discarded_at", discardedAt,
				"error", err)
			return nil, err
		}
	}
	if wasDiscarded {
		p.mu.Lock()
		delete(p.discarded, k)
		p.mu.Unlock()
	}

	ctx = WithDisabledSkills(ctx, sc.disabledSkills)
	ctx = WithProvisionEnv(ctx, sc.provisionEnv)
	ctx = WithProjectWorkspaceMode(ctx, sc.mode)
	for _, resolve := range sc.provisionEnvResolvers {
		ctx = WithProvisionEnvResolver(ctx, resolve)
	}
	ex, err := p.inner.Get(ctx, sc.agentID, sc.projectID, sc.sessionID)
	if err != nil {
		return nil, err
	}
	if p.workspace != nil {
		storeProjectID, storeSessionID := sc.storeScope()
		_, runtimeManaged := p.inner.(runtimeManagedWorkspace)
		latest := p.workspaceWatermark(ctx, sc)
		_, selfHydrates := p.inner.(workspaceAware)
		switch {
		case !hasHydrated:
			logx.Debug(ctx, "workspace hydrate watermark check",
				"agent", sc.agentID,
				"project", sc.projectID,
				"session", sc.sessionID,
				"has_hydrated", hasHydrated,
				"last_hydrated", lastHydrated,
				"latest_workspace", latest,
				"runtime_managed", runtimeManaged,
				"self_hydrates", selfHydrates,
				"action", "initial_hydrate")
			switch {
			case runtimeManaged:
				p.markHydrated(k, latest)
			case selfHydrates:
				p.markHydrated(k, latest)
			default:
				result := hydrateWorkspace(ctx, p.workspace, ex, sc.agentID, storeProjectID, storeSessionID, defaultSandboxRoot)
				if shouldMarkHydrated(result) {
					p.markHydrated(k, latest)
				}
			}
		case latest.After(lastHydrated):
			logx.Debug(ctx, "workspace hydrate watermark check",
				"agent", sc.agentID,
				"project", sc.projectID,
				"session", sc.sessionID,
				"has_hydrated", hasHydrated,
				"last_hydrated", lastHydrated,
				"latest_workspace", latest,
				"runtime_managed", runtimeManaged,
				"self_hydrates", selfHydrates,
				"action", "rehydrate")
			switch {
			case runtimeManaged:
				p.markHydrated(k, latest)
			case selfHydrates:
				p.markHydrated(k, latest)
			default:
				result := hydrateWorkspace(ctx, p.workspace, ex, sc.agentID, storeProjectID, storeSessionID, defaultSandboxRoot)
				if shouldMarkHydrated(result) {
					p.markHydrated(k, latest)
				}
			}
		default:
			logx.Debug(ctx, "workspace hydrate watermark check",
				"agent", sc.agentID,
				"project", sc.projectID,
				"session", sc.sessionID,
				"has_hydrated", hasHydrated,
				"last_hydrated", lastHydrated,
				"latest_workspace", latest,
				"runtime_managed", runtimeManaged,
				"self_hydrates", selfHydrates,
				"action", "skip")
		}
	}
	return ex, nil
}

func shouldMarkHydrated(result hydrateResult) bool {
	if result.Total == 0 {
		return true
	}
	if result.Failed == 0 {
		return true
	}
	return result.Copied > 0
}

// workspaceWatermark returns the newest ModTime currently visible in the
// durable workspace store for this sandbox scope. LifecyclePool uses it as a
// cheap "has catalog changed since the sandbox was hydrated?" signal; exact
// content comparison would require reading every blob on every tool call.
func (p *LifecyclePool) workspaceWatermark(ctx context.Context, sc sandboxScope) time.Time {
	if p.workspace == nil {
		return time.Time{}
	}
	storeProjectID, storeSessionID := sc.storeScope()
	objs, err := p.workspace.List(ctx, sc.agentID, storeProjectID, storeSessionID)
	if err != nil {
		logx.Warn(ctx, "workspace hydrate watermark: list failed", "agent", sc.agentID, "project", sc.projectID, "session", sc.sessionID, "error", err)
		return time.Time{}
	}
	var latest time.Time
	for _, obj := range objs {
		if obj.ModTime.After(latest) {
			latest = obj.ModTime
		}
	}
	return latest
}

// markHydrated records the catalog watermark that has been copied into the
// live sandbox. A zero watermark is meaningful: it means the sandbox has been
// checked against an empty or timestamp-less store, but future non-zero
// workspace updates should still trigger a re-hydrate.
func (p *LifecyclePool) markHydrated(k string, watermark time.Time) {
	p.mu.Lock()
	p.hydratedAt[k] = watermark
	p.mu.Unlock()
}

// catalogFileSafeToDelete reports whether a missing sandbox snapshot entry can
// be treated as a user delete. Only files older than the last hydrate watermark
// are safe: files written at/after that watermark may have been added through
// workspace.Store while the live sandbox has not observed them yet.
func (p *LifecyclePool) catalogFileSafeToDelete(sc sandboxScope, obj workspace.ObjectInfo) bool {
	k := poolKey(sc.agentID, sc.projectID, sc.sessionID)
	p.mu.Lock()
	watermark := p.hydratedAt[k]
	p.mu.Unlock()
	if obj.ModTime.IsZero() || watermark.IsZero() {
		return false
	}
	return obj.ModTime.Before(watermark)
}

// lazyExecutor is what Get() hands back. Each tool call routes through
// pool.getInner which (a) refreshes the idle timer and (b) lazily creates
// the real sandbox if this is the first call since last eviction.
type lazyExecutor struct {
	pool  *LifecyclePool
	scope sandboxScope
}

func (l *lazyExecutor) Exec(ctx context.Context, command string, timeout time.Duration) (string, error) {
	ex, err := l.pool.getInner(ctx, l.scope)
	if err != nil {
		return "", err
	}
	out, execErr := ex.Exec(ctx, command, timeout)
	// Post-exec sync: push any new/changed files from the sandbox
	// /workspace into the durable catalog so the UI panel can see them.
	//
	// Cloud sandboxes (RemoteWorkspace): files live only inside the remote
	// box — without this pull they never reach the host workspace.Store
	// that the UI and signed URLs read from.
	//
	// Docker (bind-mount, local): files appear on the host filesystem
	// the moment exec returns, BUT the workspace panel reads the *catalog*
	// (workspace.Store), not the raw filesystem. Without a catalog Put the
	// UI shows nothing until idle eviction flushes (default 10 min).
	// SnapshotWorkspace walks the bind-mount dir (already on host, fast
	// local I/O) so calling it here is cheap. Size-based dedup inside
	// syncSnapshot keeps re-uploads minimal.
	//
	// Condition: any executor that implements WorkspaceSnapshotter, which
	// covers both Docker (bind-mount walk) and E2B/Boxlite (tar-over-exec).
	// Best-effort — never overrides the exec result.
	if _, ok := ex.(WorkspaceSnapshotter); ok {
		syncCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), postExecSnapshotSyncTimeout)
		l.pool.syncSnapshot(syncCtx, l.scope, ex, "post-exec", execErr == nil)
		cancel()
	}
	if l.pool.runtime != nil {
		_ = l.pool.runtime.markUsed(l.scope.agentID, l.scope.projectID, l.scope.sessionID, time.Now())
	}
	return out, execErr
}

func (l *lazyExecutor) ReadFile(ctx context.Context, path string) (string, error) {
	ex, err := l.pool.getInner(ctx, l.scope)
	if err != nil {
		return "", err
	}
	out, err := ex.ReadFile(ctx, path)
	if l.pool.runtime != nil {
		_ = l.pool.runtime.markUsed(l.scope.agentID, l.scope.projectID, l.scope.sessionID, time.Now())
	}
	return out, err
}

func (l *lazyExecutor) WriteFile(ctx context.Context, path, content string) (string, error) {
	ex, err := l.pool.getInner(ctx, l.scope)
	if err != nil {
		return "", err
	}
	out, writeErr := ex.WriteFile(ctx, path, content)
	// Mirror writes to the durable store for any sandbox executor whose
	// workspace is tracked via WorkspaceSnapshotter. This covers:
	//
	//   Remote sandboxes (E2B / Boxlite — RemoteWorkspace): files live
	//   only inside the remote box — without this pull they never reach
	//   the host workspace.Store that the UI and signed URLs read from.
	//
	//   Docker (bind-mount, local — WorkspaceSnapshotter but NOT
	//   RemoteWorkspace): the file appears on the host bind-mount path
	//   immediately, but the workspace panel reads the *catalog*
	//   (workspace.Store), not the raw filesystem. Without a catalog Put
	//   the UI shows nothing until the next idle-eviction snapshot flush
	//   (default 10 min). mirrorSandboxWrite only handles paths that start
	//   with /workspace/, so a relative-path write that went through
	//   RouteWorkspaceStore (already catalog-backed) is unaffected.
	//
	// Best-effort — never overrides the write result.
	if writeErr == nil {
		if _, ok := ex.(WorkspaceSnapshotter); ok {
			l.pool.mirrorSandboxWrite(ctx, l.scope, path, content)
		}
	}
	if l.pool.runtime != nil {
		_ = l.pool.runtime.markUsed(l.scope.agentID, l.scope.projectID, l.scope.sessionID, time.Now())
	}
	return out, writeErr
}

// mirrorSandboxWrite copies a single sandbox-side write into the durable
// workspace.Store. Skips paths outside /workspace (e.g. /tmp/, /home/user/)
// since those have no store mapping. Mirrors the sessionID-scoped Put that
// syncSnapshot uses, so write_file and exec-generated files land in the
// same store location.
func (p *LifecyclePool) mirrorSandboxWrite(ctx context.Context, sc sandboxScope, sandboxPath, content string) {
	if p.workspace == nil {
		return
	}
	unlock := p.lockWorkspaceSync(sc)
	defer unlock()
	const prefix = "/workspace/"
	if !strings.HasPrefix(sandboxPath, prefix) {
		return
	}
	key := strings.TrimPrefix(sandboxPath, prefix)
	if key == "" {
		return
	}
	storeProjectID, storeSessionID := sc.storeScope()
	if err := p.workspace.Put(ctx, sc.agentID, storeProjectID, storeSessionID, key,
		bytesReader([]byte(content)), int64(len(content)), ""); err != nil {
		logx.Warn(ctx, "sandbox sync: write_file mirror failed",
			"agent", sc.agentID, "project", sc.projectID, "session", sc.sessionID,
			"path", key, "error", err)
		return
	}
	if p.runtime != nil {
		_ = p.runtime.markCatalogSynced(sc.agentID, sc.projectID, sc.sessionID, key, []byte(content))
	}
	logx.Debug(ctx, "sandbox synced to workspace store", "agent", sc.agentID, "session", sc.sessionID, "cause", "post-write", "path", key)
}

func (p *LifecyclePool) lockWorkspaceSync(sc sandboxScope) func() {
	key := poolKey(sc.agentID, sc.projectID, sc.sessionID)
	muAny, _ := p.syncLocks.LoadOrStore(key, &sync.Mutex{})
	mu := muAny.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

func (l *lazyExecutor) ListDir(ctx context.Context, path string) (string, error) {
	ex, err := l.pool.getInner(ctx, l.scope)
	if err != nil {
		return "", err
	}
	out, err := ex.ListDir(ctx, path)
	if l.pool.runtime != nil {
		_ = l.pool.runtime.markUsed(l.scope.agentID, l.scope.projectID, l.scope.sessionID, time.Now())
	}
	return out, err
}

// Close on a lazy proxy is a no-op — the underlying executor's lifetime is
// owned by the LifecyclePool, not by any individual caller holding a
// handle. Real teardown happens via LifecyclePool.Release / CloseAll.
func (l *lazyExecutor) Close() error { return nil }

func lazyExecutorContextErr(ctx context.Context) error {
	if ctx == nil {
		return nil
	}
	if err := ctx.Err(); err != nil {
		if cause := context.Cause(ctx); cause != nil && !errors.Is(cause, err) {
			return cause
		}
		return err
	}
	return nil
}

// Backend reports the provider name by delegating to the inner pool, which
// knows it as a type-level constant. No need to materialize a real
// executor — the answer is static for the pool's lifetime.
func (l *lazyExecutor) Backend() string { return l.pool.inner.Backend() }

// Backend on LifecyclePool delegates to the wrapped inner pool. Mirrors
// the per-executor Backend so callers can ask "which provider is this?"
// at any layer of the wrapper stack.
func (p *LifecyclePool) Backend() string { return p.inner.Backend() }

// Ensure interfaces are satisfied.
var (
	_ Executor     = (*lazyExecutor)(nil)
	_ ExecutorPool = (*LifecyclePool)(nil)
)
