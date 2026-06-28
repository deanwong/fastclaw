package sandbox

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/workspace"
)

// fakeExecutor counts Exec calls so tests can prove the sandbox was actually
// invoked (or wasn't). Also records WriteFile targets so hydrate tests can
// check which paths landed inside the sandbox.
type fakeExecutor struct {
	execs    int32
	closed   int32
	agentID  string
	writeErr error

	mu     sync.Mutex
	writes map[string]string
}

func (f *fakeExecutor) Exec(ctx context.Context, command string, timeout time.Duration) (string, error) {
	atomic.AddInt32(&f.execs, 1)
	return "ok", nil
}
func (f *fakeExecutor) ReadFile(ctx context.Context, path string) (string, error) { return "", nil }
func (f *fakeExecutor) WriteFile(ctx context.Context, p, c string) (string, error) {
	if f.writeErr != nil {
		return "", f.writeErr
	}
	f.mu.Lock()
	if f.writes == nil {
		f.writes = map[string]string{}
	}
	f.writes[p] = c
	f.mu.Unlock()
	return "", nil
}
func (f *fakeExecutor) ListDir(ctx context.Context, path string) (string, error) { return "", nil }
func (f *fakeExecutor) Backend() string                                          { return "fake" }
func (f *fakeExecutor) Close() error {
	atomic.AddInt32(&f.closed, 1)
	return nil
}

// fakePool tracks created/released executors so tests can assert lifecycle
// events happened in the right order.
type fakePool struct {
	creates          int32
	releases         int32
	closedAll        int32
	live             map[string]*fakeExecutor
	lastProvisionEnv map[string]string
}

func newFakePool() *fakePool { return &fakePool{live: map[string]*fakeExecutor{}} }

func (p *fakePool) Get(ctx context.Context, agentID, projectID, sessionID string) (Executor, error) {
	key := poolKey(agentID, projectID, sessionID)
	if ex, ok := p.live[key]; ok {
		return ex, nil
	}
	atomic.AddInt32(&p.creates, 1)
	p.lastProvisionEnv = ProvisionEnvFromContext(ctx)
	ex := &fakeExecutor{agentID: key}
	p.live[key] = ex
	return ex, nil
}

func (p *fakePool) Release(agentID, projectID, sessionID string) error {
	atomic.AddInt32(&p.releases, 1)
	key := poolKey(agentID, projectID, sessionID)
	if ex, ok := p.live[key]; ok {
		delete(p.live, key)
		return ex.Close()
	}
	return nil
}

func (p *fakePool) Backend() string { return "fake" }

func (p *fakePool) CloseAll() {
	atomic.AddInt32(&p.closedAll, 1)
	for id, ex := range p.live {
		ex.Close()
		delete(p.live, id)
	}
}

// TestLifecycle_LazyCreation proves that calling Get on the LifecyclePool
// does NOT hit the inner pool until the first real tool call. This is the
// main cost-saver: an agent that just chats never spawns a sandbox.
func TestLifecycle_LazyCreation(t *testing.T) {
	inner := newFakePool()
	lp := NewLifecyclePool(inner, 0, 0) // eviction disabled
	lp.Start()
	defer lp.CloseAll()

	ex, err := lp.Get(context.Background(), "alice", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if got := atomic.LoadInt32(&inner.creates); got != 0 {
		t.Fatalf("expected 0 creates after Get; got %d", got)
	}

	// First tool call should trigger lazy creation.
	if _, err := ex.Exec(context.Background(), "echo hi", time.Second); err != nil {
		t.Fatal(err)
	}
	if got := atomic.LoadInt32(&inner.creates); got != 1 {
		t.Fatalf("expected 1 create after Exec; got %d", got)
	}

	// Second call reuses the cached executor.
	if _, err := ex.Exec(context.Background(), "echo bye", time.Second); err != nil {
		t.Fatal(err)
	}
	if got := atomic.LoadInt32(&inner.creates); got != 1 {
		t.Fatalf("expected still 1 create after second Exec; got %d", got)
	}
}

func TestLifecycle_CanceledLazyExecutorAfterDiscardDoesNotCreate(t *testing.T) {
	inner := newFakePool()
	lp := NewLifecyclePool(inner, 0, 0)
	lp.Start()
	defer lp.CloseAll()

	ex, err := lp.Get(context.Background(), "alice", "", "session-1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ex.Exec(context.Background(), "echo warmup", time.Second); err != nil {
		t.Fatal(err)
	}
	if got := atomic.LoadInt32(&inner.creates); got != 1 {
		t.Fatalf("expected warmup create; got %d", got)
	}
	if err := lp.Discard("alice", "", "session-1"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := ex.Exec(ctx, "echo hi", time.Second); !errors.Is(err, context.Canceled) {
		t.Fatalf("Exec error = %v, want context.Canceled", err)
	}
	if _, err := ex.WriteFile(ctx, "/workspace/a.txt", "a"); !errors.Is(err, context.Canceled) {
		t.Fatalf("WriteFile error = %v, want context.Canceled", err)
	}
	if _, err := ex.ReadFile(ctx, "/workspace/a.txt"); !errors.Is(err, context.Canceled) {
		t.Fatalf("ReadFile error = %v, want context.Canceled", err)
	}
	if _, err := ex.ListDir(ctx, "/workspace"); !errors.Is(err, context.Canceled) {
		t.Fatalf("ListDir error = %v, want context.Canceled", err)
	}
	if got := atomic.LoadInt32(&inner.creates); got != 1 {
		t.Fatalf("expected canceled discarded lazy executor to avoid recreate; got %d", got)
	}
}

func TestLifecycle_PreservesProvisionEnvUntilLazyCreate(t *testing.T) {
	inner := newFakePool()
	lp := NewLifecyclePool(inner, 0, 0)
	lp.Start()
	defer lp.CloseAll()

	ctx := WithProvisionEnv(context.Background(), map[string]string{
		"AGENTOS_UNIT_TOKEN": "jwt-token",
	})
	ex, err := lp.Get(ctx, "alice", "", "session-1")
	if err != nil {
		t.Fatal(err)
	}
	if got := atomic.LoadInt32(&inner.creates); got != 0 {
		t.Fatalf("expected lazy Get to avoid create; got %d", got)
	}

	if _, err := ex.Exec(context.Background(), "echo hi", time.Second); err != nil {
		t.Fatal(err)
	}
	if got := inner.lastProvisionEnv["AGENTOS_UNIT_TOKEN"]; got != "jwt-token" {
		t.Fatalf("provision env token = %q", got)
	}
}

// TestLifecycle_IdleEviction proves the sweeper Release()s sandboxes after
// they've been unused for IdleTTL.
func TestLifecycle_IdleEviction(t *testing.T) {
	inner := newFakePool()
	// Tight times so the test is fast; sweep twice per TTL window.
	lp := NewLifecyclePool(inner, 50*time.Millisecond, 20*time.Millisecond)
	lp.Start()
	defer lp.CloseAll()

	ex, _ := lp.Get(context.Background(), "bob", "", "")
	ex.Exec(context.Background(), "ls", time.Second)

	if got := atomic.LoadInt32(&inner.creates); got != 1 {
		t.Fatalf("expected 1 create; got %d", got)
	}

	// Wait longer than the TTL — sweeper should release.
	time.Sleep(150 * time.Millisecond)
	if got := atomic.LoadInt32(&inner.releases); got < 1 {
		t.Fatalf("expected release after idle; got %d", got)
	}

	// A new call after eviction recreates.
	ex.Exec(context.Background(), "ls", time.Second)
	if got := atomic.LoadInt32(&inner.creates); got != 2 {
		t.Fatalf("expected 2 creates (first + after eviction); got %d", got)
	}
}

// fakeWorkspace is an in-memory workspace.Store for tests that stashes
// objects under {agent}/{path}. Minimal fields — enough for hydrate to
// iterate and read.
type fakeWorkspace struct {
	mu      sync.Mutex
	objects map[string]map[string][]byte // agentID → path → bytes
	modTime map[string]map[string]time.Time
	clock   time.Time
}

func newFakeWorkspace() *fakeWorkspace {
	return &fakeWorkspace{
		objects: map[string]map[string][]byte{},
		modTime: map[string]map[string]time.Time{},
		clock:   time.Unix(1_700_000_000, 0).UTC(),
	}
}

func (w *fakeWorkspace) put(agentID, path string, data []byte) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, ok := w.objects[agentID]; !ok {
		w.objects[agentID] = map[string][]byte{}
	}
	if _, ok := w.modTime[agentID]; !ok {
		w.modTime[agentID] = map[string]time.Time{}
	}
	w.clock = w.clock.Add(time.Second)
	w.objects[agentID][path] = data
	w.modTime[agentID][path] = w.clock
}

// scopeKey collapses (agent, session) into the per-test in-memory key.
// Empty session keeps the "agent shared" bucket so existing tests that
// don't care about sessions still work without changes.
func wsScopeKey(agentID, sessionID string) string {
	if sessionID == "" {
		return agentID
	}
	return agentID + ":" + sessionID
}

func (w *fakeWorkspace) Put(ctx context.Context, agentID, projectID, sessionID, p string, r io.Reader, _ int64, _ string) error {
	buf, _ := io.ReadAll(r)
	w.put(wsScopeKey(agentID, scopeForKey(projectID, sessionID)), p, buf)
	return nil
}

func (w *fakeWorkspace) Get(ctx context.Context, agentID, projectID, sessionID, p string) (io.ReadCloser, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	data, ok := w.objects[wsScopeKey(agentID, scopeForKey(projectID, sessionID))][p]
	if !ok {
		return nil, workspace.ErrNotFound
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

func (w *fakeWorkspace) Stat(ctx context.Context, agentID, projectID, sessionID, p string) (*workspace.ObjectInfo, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	data, ok := w.objects[wsScopeKey(agentID, scopeForKey(projectID, sessionID))][p]
	if !ok {
		return nil, workspace.ErrNotFound
	}
	key := wsScopeKey(agentID, scopeForKey(projectID, sessionID))
	return &workspace.ObjectInfo{Path: p, Size: int64(len(data)), ModTime: w.modTime[key][p]}, nil
}

func (w *fakeWorkspace) List(ctx context.Context, agentID, projectID, sessionID string) ([]workspace.ObjectInfo, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []workspace.ObjectInfo
	key := wsScopeKey(agentID, scopeForKey(projectID, sessionID))
	for p, data := range w.objects[key] {
		out = append(out, workspace.ObjectInfo{Path: p, Size: int64(len(data)), ModTime: w.modTime[key][p]})
	}
	return out, nil
}

func (w *fakeWorkspace) Delete(ctx context.Context, agentID, projectID, sessionID, p string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.objects[wsScopeKey(agentID, scopeForKey(projectID, sessionID))], p)
	return nil
}

func (w *fakeWorkspace) Move(ctx context.Context, agentID, fromProjectID, fromSessionID, toProjectID, toSessionID string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	srcKey := wsScopeKey(agentID, scopeForKey(fromProjectID, fromSessionID))
	dstKey := wsScopeKey(agentID, scopeForKey(toProjectID, toSessionID))
	if srcKey == dstKey {
		return nil
	}
	if existing, ok := w.objects[dstKey]; ok && len(existing) > 0 {
		return workspace.ErrMoveDestinationExists
	}
	if src, ok := w.objects[srcKey]; ok {
		w.objects[dstKey] = src
		delete(w.objects, srcKey)
	}
	return nil
}

func (w *fakeWorkspace) SignedURL(ctx context.Context, agentID, projectID, sessionID, p string, ttl time.Duration) (string, error) {
	return "", workspace.ErrSignedURLUnsupported
}

type blockingWorkspace struct {
	*fakeWorkspace
	enter chan string
	block chan struct{}
}

func newBlockingWorkspace() *blockingWorkspace {
	return &blockingWorkspace{
		fakeWorkspace: newFakeWorkspace(),
		enter:         make(chan string, 10),
		block:         make(chan struct{}),
	}
}

func (w *blockingWorkspace) Put(ctx context.Context, agentID, projectID, sessionID, p string, r io.Reader, size int64, contentType string) error {
	w.enter <- p
	<-w.block
	return w.fakeWorkspace.Put(ctx, agentID, projectID, sessionID, p, r, size, contentType)
}

// scopeForKey collapses the (project, session) tuple to a single string
// the test fakes can use as a map sub-key. Project wins so all chats in
// one project share a slot, mirroring production scopeDir logic.
func scopeForKey(projectID, sessionID string) string {
	if projectID != "" {
		return "p:" + projectID
	}
	return sessionID
}

// TestLifecycle_HydrateOnCreate proves that the first tool call triggers
// a copy from workspace.Store into the sandbox, and that a second call on
// the same live sandbox does not re-hydrate.
func TestLifecycle_HydrateOnCreate(t *testing.T) {
	inner := newFakePool()
	ws := newFakeWorkspace()
	ws.put("dave", "report.pdf", []byte("pdf-bytes"))
	ws.put("dave", "scripts/gen.py", []byte("print(1)"))

	lp := NewLifecyclePool(inner, 0, 0)
	lp.SetWorkspace(ws)
	lp.Start()
	defer lp.CloseAll()

	ex, _ := lp.Get(context.Background(), "dave", "", "")
	ex.Exec(context.Background(), "ls /workspace", time.Second)

	// Grab the underlying fake executor to inspect writes.
	underlying := inner.live["dave"]
	if underlying == nil {
		t.Fatal("expected inner pool to hold the created executor")
	}
	underlying.mu.Lock()
	writes := len(underlying.writes)
	hasReport := strings.Contains(strings.Join(mapKeys(underlying.writes), ","), "report.pdf")
	hasScript := strings.Contains(strings.Join(mapKeys(underlying.writes), ","), "gen.py")
	underlying.mu.Unlock()

	if writes != 2 {
		t.Fatalf("expected 2 hydrate writes; got %d", writes)
	}
	if !hasReport || !hasScript {
		t.Fatalf("hydrate missed files: writes=%+v", underlying.writes)
	}

	// Second tool call should NOT trigger another hydrate (idempotent
	// during the sandbox's life).
	ex.Exec(context.Background(), "ls", time.Second)
	underlying.mu.Lock()
	writesAfter := len(underlying.writes)
	underlying.mu.Unlock()
	if writesAfter != writes {
		t.Fatalf("second exec triggered re-hydrate; writes grew from %d to %d", writes, writesAfter)
	}
}

func TestLifecycle_RehydratesWhenWorkspaceStoreChanges(t *testing.T) {
	inner := newFakePool()
	ws := newFakeWorkspace()
	ws.put("dave", "existing.txt", []byte("old"))

	lp := NewLifecyclePool(inner, 0, 0)
	lp.SetWorkspace(ws)
	lp.Start()
	defer lp.CloseAll()

	ex, _ := lp.Get(context.Background(), "dave", "", "session-1")
	if _, err := ex.Exec(context.Background(), "ls /workspace", time.Second); err != nil {
		t.Fatal(err)
	}
	underlying := inner.live[poolKey("dave", "", "session-1")]
	if underlying == nil {
		t.Fatal("expected inner pool to hold the created executor")
	}

	const filename = "数智解决方案团队2023 Q1 OKR.pdf"
	if err := ws.Put(context.Background(), "dave", "", "session-1", filename, bytes.NewReader([]byte("pdf")), 3, "application/pdf"); err != nil {
		t.Fatal(err)
	}
	if _, err := ex.Exec(context.Background(), "python read_pdf.py", time.Second); err != nil {
		t.Fatal(err)
	}

	underlying.mu.Lock()
	_, ok := underlying.writes[defaultSandboxRoot+"/"+filename]
	underlying.mu.Unlock()
	if !ok {
		t.Fatalf("new workspace upload %q was not hydrated into the live sandbox", filename)
	}
}

func TestLifecycle_DoesNotMarkHydratedWhenHydrateFullyFails(t *testing.T) {
	inner := newFakePool()
	ws := newFakeWorkspace()
	ws.put("dave", "report.pdf", []byte("pdf-bytes"))

	lp := NewLifecyclePool(inner, 0, 0)
	lp.SetWorkspace(ws)
	lp.Start()
	defer lp.CloseAll()

	inner.live["dave"] = &fakeExecutor{agentID: "dave", writeErr: errors.New("permission denied")}
	ex, _ := lp.Get(context.Background(), "dave", "", "")
	if _, err := ex.Exec(context.Background(), "ls /workspace", time.Second); err != nil {
		t.Fatal(err)
	}
	underlying := inner.live["dave"]
	if underlying == nil {
		t.Fatal("expected underlying executor")
	}

	lp.mu.Lock()
	watermark := lp.hydratedAt["dave"]
	lp.mu.Unlock()
	if !watermark.IsZero() {
		t.Fatalf("expected hydrate watermark to remain unset after full failure, got %v", watermark)
	}

	ws.put("dave", "retry.txt", []byte("retry"))
	underlying.writeErr = nil
	if _, err := ex.Exec(context.Background(), "ls /workspace", time.Second); err != nil {
		t.Fatal(err)
	}

	underlying.mu.Lock()
	_, ok := underlying.writes[defaultSandboxRoot+"/retry.txt"]
	underlying.mu.Unlock()
	if !ok {
		t.Fatalf("expected hydrate retry after prior full failure")
	}
}

func mapKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// snapshottingExecutor is a fakeExecutor that also implements
// WorkspaceSnapshotter so we can verify flush-on-evict copies the right
// bytes to the store.
type snapshottingExecutor struct {
	fakeExecutor
	workspaceRoot string
	files         map[string][]byte
	err           error
}

func (s *snapshottingExecutor) Exec(ctx context.Context, command string, timeout time.Duration) (string, error) {
	atomic.AddInt32(&s.execs, 1)
	if s.err != nil {
		return "", s.err
	}
	return "ok", nil
}

func (s *snapshottingExecutor) SnapshotWorkspace(ctx context.Context) (map[string][]byte, error) {
	out := make(map[string][]byte, len(s.files))
	for k, v := range s.files {
		out[k] = v
	}
	return out, nil
}

// fakePool that returns a snapshottingExecutor on first Get, so the
// lifecycle pool sees a backend that supports SnapshotWorkspace.
type snappingPool struct {
	fakePool
	current *snapshottingExecutor
}

func newSnappingPool(files map[string][]byte) *snappingPool {
	return &snappingPool{
		fakePool: *newFakePool(),
		current:  &snapshottingExecutor{files: files},
	}
}

func (p *snappingPool) Get(ctx context.Context, agentID, projectID, sessionID string) (Executor, error) {
	key := poolKey(agentID, projectID, sessionID)
	if _, ok := p.fakePool.live[key]; !ok {
		atomic.AddInt32(&p.fakePool.creates, 1)
		// Lie: stash the underlying fakeExecutor in fakePool.live so
		// Release knows to clean, but return the snapshotter so type-
		// assertion works.
		p.fakePool.live[key] = &p.current.fakeExecutor
	}
	return p.current, nil
}

// TestLifecycle_FlushOnEvict proves that files the sandbox wrote (but
// weren't routed through write_file) get copied into workspace.Store when
// the sandbox is idle-evicted.
func TestLifecycle_FlushOnEvict(t *testing.T) {
	ws := newFakeWorkspace()
	files := map[string][]byte{
		"new_artifact.txt": []byte("hello from exec"),
		"subdir/data.json": []byte(`{"ok":true}`),
	}
	pool := newSnappingPool(files)

	lp := NewLifecyclePool(pool, 40*time.Millisecond, 15*time.Millisecond)
	lp.SetWorkspace(ws)
	lp.Start()
	defer lp.CloseAll()

	ex, _ := lp.Get(context.Background(), "erin", "", "")
	ex.Exec(context.Background(), "python generate.py", time.Second)

	// Wait past idle TTL so the sweeper evicts — flush should fire.
	time.Sleep(150 * time.Millisecond)

	// Both files should now be in the workspace store.
	for path, want := range files {
		got, err := ws.Get(context.Background(), "erin", "", "", path)
		if err != nil {
			t.Fatalf("expected flushed file %q in store: %v", path, err)
		}
		data, _ := io.ReadAll(got)
		got.Close()
		if string(data) != string(want) {
			t.Fatalf("flushed %q content mismatch: got %q want %q", path, data, want)
		}
	}
}

func TestLifecycle_WorkspaceSyncSerializesSameScopeWrites(t *testing.T) {
	ws := newBlockingWorkspace()
	lp := NewLifecyclePool(newFakePool(), 0, 0)
	lp.SetWorkspace(ws)
	sc := sandboxScope{agentID: "erin", sessionID: "session-1"}
	snapshotter := &snapshottingExecutor{
		files: map[string][]byte{
			"snapshot.txt": []byte("from snapshot"),
		},
	}

	snapshotDone := make(chan struct{})
	go func() {
		lp.syncSnapshot(context.Background(), sc, snapshotter, "post-exec", true)
		close(snapshotDone)
	}()

	select {
	case got := <-ws.enter:
		if got != "snapshot.txt" {
			t.Fatalf("first put path = %q, want snapshot.txt", got)
		}
	case <-time.After(time.Second):
		t.Fatalf("snapshot put did not start")
	}

	mirrorDone := make(chan struct{})
	go func() {
		lp.mirrorSandboxWrite(context.Background(), sc, "/workspace/mirror.txt", "from mirror")
		close(mirrorDone)
	}()

	select {
	case got := <-ws.enter:
		t.Fatalf("mirror put entered while snapshot put was blocked: %q", got)
	case <-time.After(50 * time.Millisecond):
	}

	close(ws.block)
	select {
	case <-snapshotDone:
	case <-time.After(time.Second):
		t.Fatalf("snapshot sync did not finish")
	}
	select {
	case got := <-ws.enter:
		if got != "mirror.txt" {
			t.Fatalf("second put path = %q, want mirror.txt", got)
		}
	case <-time.After(time.Second):
		t.Fatalf("expected mirror put after snapshot released")
	}
	select {
	case <-mirrorDone:
	case <-time.After(time.Second):
		t.Fatalf("mirror sync did not finish")
	}
}

func TestLifecycle_ReleaseFlushesSnapshotBeforeInnerRelease(t *testing.T) {
	ws := newFakeWorkspace()
	files := map[string][]byte{"final.txt": []byte("saved")}
	pool := newSnappingPool(files)

	lp := NewLifecyclePool(pool, 0, 0)
	lp.SetWorkspace(ws)
	lp.Start()
	defer lp.CloseAll()

	ex, _ := lp.Get(context.Background(), "erin", "", "session-1")
	if _, err := ex.Exec(context.Background(), "python generate.py", time.Second); err != nil {
		t.Fatal(err)
	}
	if err := lp.Release("erin", "", "session-1"); err != nil {
		t.Fatal(err)
	}

	rc, err := ws.Get(context.Background(), "erin", "", "session-1", "final.txt")
	if err != nil {
		t.Fatalf("release did not flush snapshot: %v", err)
	}
	rc.Close()
}

func TestLifecycle_DiscardDoesNotCreateSandboxForFlush(t *testing.T) {
	ws := newFakeWorkspace()
	pool := newSnappingPool(map[string][]byte{"cancelled.txt": []byte("saved")})

	lp := NewLifecyclePool(pool, 0, 0)
	lp.SetWorkspace(ws)
	lp.Start()
	defer lp.CloseAll()

	if _, err := lp.Get(context.Background(), "erin", "", "session-cancel"); err != nil {
		t.Fatal(err)
	}
	if err := lp.Discard("erin", "", "session-cancel"); err != nil {
		t.Fatal(err)
	}
	if got := atomic.LoadInt32(&pool.creates); got != 0 {
		t.Fatalf("discard created sandbox for flush: creates=%d", got)
	}
}

func TestLifecycle_CloseAllFlushesSnapshotsBeforeClose(t *testing.T) {
	ws := newFakeWorkspace()
	files := map[string][]byte{"shutdown.txt": []byte("saved")}
	pool := newSnappingPool(files)

	lp := NewLifecyclePool(pool, time.Second, time.Second)
	lp.SetWorkspace(ws)
	lp.Start()

	ex, _ := lp.Get(context.Background(), "erin", "", "session-2")
	if _, err := ex.Exec(context.Background(), "python generate.py", time.Second); err != nil {
		t.Fatal(err)
	}
	lp.CloseAll()

	rc, err := ws.Get(context.Background(), "erin", "", "session-2", "shutdown.txt")
	if err != nil {
		t.Fatalf("close all did not flush snapshot: %v", err)
	}
	rc.Close()
}

func TestLifecycle_SyncSnapshotSkipsInternalMaterializedFiles(t *testing.T) {
	ws := newFakeWorkspace()
	files := map[string][]byte{
		".session-marker":              []byte("internal"),
		".fastclaw-materialized-ready": []byte("ok"),
		"visible.md":                   []byte("visible"),
		"nested/.session-marker":       []byte("nested marker is user content"),
	}
	pool := newSnappingPool(files)

	lp := NewLifecyclePool(pool, 0, 0)
	lp.SetWorkspace(ws)

	ex, _ := lp.Get(context.Background(), "erin", "", "session-1")
	ex.Exec(context.Background(), "python generate.py", time.Second)

	if _, err := ws.Get(context.Background(), "erin", "", "session-1", "visible.md"); err != nil {
		t.Fatalf("expected visible file in store: %v", err)
	}
	for _, path := range []string{".session-marker", ".fastclaw-materialized-ready"} {
		if _, err := ws.Get(context.Background(), "erin", "", "session-1", path); err == nil {
			t.Fatalf("internal file %q was synced into workspace store", path)
		}
	}
	if _, err := ws.Get(context.Background(), "erin", "", "session-1", "nested/.session-marker"); err != nil {
		t.Fatalf("expected nested user file to remain syncable: %v", err)
	}
}

func TestLifecycle_SyncSnapshotSkipsDependencyAndCachePaths(t *testing.T) {
	ws := newFakeWorkspace()
	files := map[string][]byte{
		"node_modules/pkg/index.js":        []byte("dependency"),
		"nested/node_modules/pkg/index.js": []byte("nested dependency"),
		".next/cache/file":                 []byte("next cache"),
		".git/config":                      []byte("git config"),
		".yarn/cache/pkg.zip":              []byte("yarn cache"),
		"src/index.ts":                     []byte("source"),
		"dist/app.js":                      []byte("artifact"),
	}
	pool := newSnappingPool(files)

	lp := NewLifecyclePool(pool, 0, 0)
	lp.SetWorkspace(ws)

	ex, _ := lp.Get(context.Background(), "erin", "", "session-1")
	ex.Exec(context.Background(), "npm test", time.Second)

	for _, path := range []string{"src/index.ts", "dist/app.js", ".git/config"} {
		if _, err := ws.Get(context.Background(), "erin", "", "session-1", path); err != nil {
			t.Fatalf("expected %q in store: %v", path, err)
		}
	}
	for _, path := range []string{
		"node_modules/pkg/index.js",
		"nested/node_modules/pkg/index.js",
		".next/cache/file",
		".yarn/cache/pkg.zip",
	} {
		if _, err := ws.Get(context.Background(), "erin", "", "session-1", path); err == nil {
			t.Fatalf("dependency/cache file %q was synced into workspace store", path)
		}
	}
}

func TestLifecycle_FailedExecDoesNotDeleteMissingCatalogFiles(t *testing.T) {
	ws := newFakeWorkspace()
	const filename = "数智解决方案团队2023 Q1 OKR.pdf"
	if err := ws.Put(context.Background(), "erin", "", "session-1", filename, bytes.NewReader([]byte("pdf")), 3, "application/pdf"); err != nil {
		t.Fatal(err)
	}
	pool := newSnappingPool(map[string][]byte{})
	pool.current.err = errors.New("no such file")

	lp := NewLifecyclePool(pool, 0, 0)
	lp.SetWorkspace(ws)

	ex, _ := lp.Get(context.Background(), "erin", "", "session-1")
	_, _ = ex.Exec(context.Background(), "python read_pdf.py", time.Second)

	rc, err := ws.Get(context.Background(), "erin", "", "session-1", filename)
	if err != nil {
		t.Fatalf("failed exec deleted catalog file %q: %v", filename, err)
	}
	rc.Close()
}

// TestLifecycle_CloseAll stops the sweeper and tears down everything.
// Important on pod shutdown so we don't leak billable sandboxes.
func TestLifecycle_CloseAll(t *testing.T) {
	inner := newFakePool()
	lp := NewLifecyclePool(inner, time.Second, 50*time.Millisecond)
	lp.Start()

	ex, _ := lp.Get(context.Background(), "carol", "", "")
	ex.Exec(context.Background(), "echo", time.Second)

	lp.CloseAll()

	if got := atomic.LoadInt32(&inner.closedAll); got != 1 {
		t.Fatalf("expected inner CloseAll to be called once; got %d", got)
	}

	// Safe to call twice.
	lp.CloseAll()
}
