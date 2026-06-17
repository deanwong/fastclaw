package workspace

import (
	"bytes"
	"context"
	"io"
	"path/filepath"
	"strings"
	"testing"
)

func TestBlobStorageKeyUsesWorkspaceRootRelativePath(t *testing.T) {
	key := blobStorageKey(
		ScopeRef{
			Kind:      ScopeKindProjectSession,
			AgentID:   "agent-1",
			ProjectID: "project-2",
			SessionID: "session-3",
		},
		"reports/2026/final.txt",
		"wf_111",
	)

	want := "agent-1/projects/project-2/session-3/reports/2026/wf-111"
	if key != want {
		t.Fatalf("unexpected key:\n got: %s\nwant: %s", key, want)
	}
}

func TestBlobStorageKeyEncodesNonASCIIPathSegments(t *testing.T) {
	key := blobStorageKey(
		ScopeRef{Kind: ScopeKindSession, AgentID: "agent-1", SessionID: "session-1"},
		"报告/客户资料/最终版.pdf",
		"wf_111",
	)

	if !strings.HasPrefix(key, "agent-1/sessions/session-1/u-") {
		t.Fatalf("expected encoded non-ASCII path segments, got %s", key)
	}
	assertObjectKeyAlphabet(t, key)
}

func TestBlobStorageKeyMapsSkillOwnersUnderWorkspaceRoot(t *testing.T) {
	tests := []struct {
		name       string
		owner      string
		wantPrefix string
	}{
		{
			name:       "global",
			owner:      "_global",
			wantPrefix: "global/skills/my-skill",
		},
		{
			name:       "user",
			owner:      "_user_user-1",
			wantPrefix: "user-user-1/skills/my-skill",
		},
		{
			name:       "agent",
			owner:      "agent-1",
			wantPrefix: "agent-1/skills/my-skill",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			key := blobStorageKey(
				ScopeRef{Kind: ScopeKindAgentRoot, AgentID: tt.owner},
				"skills/my-skill/SKILL.md",
				"wf_111",
			)
			if !strings.HasPrefix(key, tt.wantPrefix+"/wf-111") {
				t.Fatalf("unexpected key prefix:\n got: %s\nwant prefix: %s", key, tt.wantPrefix)
			}
			assertObjectKeyAlphabet(t, key)
		})
	}
}

func TestFileServiceOverwriteReusesObjectKeyAndCatalogRows(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	st := openTestCatalogStore(t, root)
	files := NewFileService(st, NewLocalBlobStore(filepath.Join(root, "blobs")))
	scope := ScopeRef{Kind: ScopeKindSession, AgentID: "agent-1", SessionID: "session-1"}

	first, err := files.Upload(ctx, scope, "notes/today.txt", []byte("v1"), "text/plain")
	if err != nil {
		t.Fatal(err)
	}
	second, err := files.Upload(ctx, scope, "notes/today.txt", []byte("v2"), "text/plain")
	if err != nil {
		t.Fatal(err)
	}
	if second.ID != first.ID {
		t.Fatalf("expected overwrite to keep file id, got %s want %s", second.ID, first.ID)
	}
	if second.CurrentBlobID != first.CurrentBlobID {
		t.Fatalf("expected overwrite to keep current blob row, got %s want %s", second.CurrentBlobID, first.CurrentBlobID)
	}

	var fileCount, blobCount int
	if err := st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM workspace_files`).Scan(&fileCount); err != nil {
		t.Fatal(err)
	}
	if err := st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM workspace_blobs`).Scan(&blobCount); err != nil {
		t.Fatal(err)
	}
	if fileCount != 1 || blobCount != 1 {
		t.Fatalf("expected one file and one blob row, got files=%d blobs=%d", fileCount, blobCount)
	}

	_, blob, err := files.GetFile(ctx, second.ID)
	if err != nil {
		t.Fatal(err)
	}
	wantKey := "agent-1/sessions/session-1/notes/" + objectKeySegment(first.ID)
	if blob.StorageKey != wantKey {
		t.Fatalf("unexpected stable storage key:\n got: %s\nwant: %s", blob.StorageKey, wantKey)
	}
	rc, err := files.blobs.GetBlob(ctx, blob.StorageKey, blob.BackendVersionID)
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	data, err := io.ReadAll(rc)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "v2" {
		t.Fatalf("expected overwritten blob content, got %q", string(data))
	}
}

func TestFileServiceUploadResurrectsDeletedPathAndReusesObjectKey(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	st := openTestCatalogStore(t, root)
	files := NewFileService(st, NewLocalBlobStore(filepath.Join(root, "blobs")))
	scope := ScopeRef{Kind: ScopeKindAgentRoot, AgentID: "agent-1"}

	first, err := files.Upload(ctx, scope, "skill-bundles/demo/bundle.tar.gz", []byte("v1"), "application/gzip")
	if err != nil {
		t.Fatal(err)
	}
	if err := files.DeleteFile(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	second, err := files.Upload(ctx, scope, "skill-bundles/demo/bundle.tar.gz", []byte("v2"), "application/gzip")
	if err != nil {
		t.Fatal(err)
	}
	if second.ID != first.ID {
		t.Fatalf("expected resurrected upload to keep file id, got %s want %s", second.ID, first.ID)
	}
	if second.CurrentBlobID != first.CurrentBlobID {
		t.Fatalf("expected resurrected upload to keep blob id, got %s want %s", second.CurrentBlobID, first.CurrentBlobID)
	}

	var fileCount, blobCount, liveCount int
	if err := st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM workspace_files`).Scan(&fileCount); err != nil {
		t.Fatal(err)
	}
	if err := st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM workspace_blobs`).Scan(&blobCount); err != nil {
		t.Fatal(err)
	}
	if err := st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM workspace_files WHERE deleted_at IS NULL`).Scan(&liveCount); err != nil {
		t.Fatal(err)
	}
	if fileCount != 1 || blobCount != 1 || liveCount != 1 {
		t.Fatalf("expected one resurrected file/blob row, got files=%d blobs=%d live=%d", fileCount, blobCount, liveCount)
	}

	_, blob, err := files.GetFile(ctx, second.ID)
	if err != nil {
		t.Fatal(err)
	}
	rc, err := files.blobs.GetBlob(ctx, blob.StorageKey, blob.BackendVersionID)
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	data, err := io.ReadAll(rc)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "v2" {
		t.Fatalf("expected resurrected blob content, got %q", string(data))
	}
}

func TestFileServiceOpenFileUsesCatalogBackendVersionID(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	st := openTestCatalogStore(t, root)
	blobs := newVersionedMemoryBlobStore()
	files := NewFileService(st, blobs)
	scope := ScopeRef{Kind: ScopeKindSession, AgentID: "agent-1", SessionID: "session-1"}

	file, err := files.Upload(ctx, scope, "notes/today.txt", []byte("v1"), "text/plain")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := files.Upload(ctx, scope, "notes/today.txt", []byte("v2"), "text/plain"); err != nil {
		t.Fatal(err)
	}

	_, rc, err := files.OpenFile(ctx, file.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	data, err := io.ReadAll(rc)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "v2" {
		t.Fatalf("expected catalog-recorded backend version content, got %q", string(data))
	}
	if blobs.lastGetVersionID != "version-2" {
		t.Fatalf("expected OpenFile to read backend version version-2, got %q", blobs.lastGetVersionID)
	}
}

func TestCatalogBackedStoreReadsAggregateSessionPath(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	st := openTestCatalogStore(t, root)
	files := NewFileService(st, NewLocalBlobStore(filepath.Join(root, "blobs")))
	store := NewCatalogBackedStore(files, nil)

	if err := store.Put(ctx, "agent-1", "", "session-1", "testing-02.md", strings.NewReader("hello"), 5, "text/plain"); err != nil {
		t.Fatal(err)
	}
	rc, err := store.Get(ctx, "agent-1", "", "", "sessions/session-1/testing-02.md")
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	data, err := io.ReadAll(rc)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "hello" {
		t.Fatalf("unexpected content %q", string(data))
	}
}

func TestCatalogStoreProjectTreeListArgsMatchDialectPlaceholders(t *testing.T) {
	view := ViewRef{Kind: ViewKindProjectTree, AgentID: "agent-1", ProjectID: "project-1", SessionID: "session-1"}

	pg := (&CatalogStore{dialect: "postgres"}).projectTreeListArgs(view)
	if len(pg) != 5 {
		t.Fatalf("postgres project tree list args = %d, want 5", len(pg))
	}

	sqlite := (&CatalogStore{dialect: "sqlite"}).projectTreeListArgs(view)
	if len(sqlite) != 6 {
		t.Fatalf("sqlite project tree list args = %d, want 6", len(sqlite))
	}
}

func TestSnapshotStorageKeyUsesWorkspaceRootRelativeViewPath(t *testing.T) {
	key := snapshotStorageKey(
		ViewRef{
			Kind:      ViewKindProjectTree,
			AgentID:   "agent-1",
			ProjectID: "project-2",
			SessionID: "session-3",
		},
		4,
	)

	want := "workspace-snapshots/project-tree-view/agent-1/projects/project-2/sessions/session-3/revision/4/snapshot"
	if key != want {
		t.Fatalf("unexpected snapshot key:\n got: %s\nwant: %s", key, want)
	}
}

type versionedMemoryBlobStore struct {
	puts             int
	data             map[string]map[string][]byte
	lastGetVersionID string
}

func newVersionedMemoryBlobStore() *versionedMemoryBlobStore {
	return &versionedMemoryBlobStore{data: make(map[string]map[string][]byte)}
}

func (b *versionedMemoryBlobStore) PutBlob(ctx context.Context, key string, r io.Reader, size int64, contentType string) (*BlobWriteInfo, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	b.puts++
	versionID := "version-" + objectKeySegment(string(rune('0'+b.puts)))
	if b.data[key] == nil {
		b.data[key] = make(map[string][]byte)
	}
	b.data[key][versionID] = data
	return &BlobWriteInfo{ETag: "etag-" + versionID, VersionID: versionID, Size: int64(len(data))}, nil
}

func (b *versionedMemoryBlobStore) GetBlob(ctx context.Context, key, versionID string) (io.ReadCloser, error) {
	b.lastGetVersionID = versionID
	data, ok := b.data[key][versionID]
	if !ok {
		return nil, ErrNotFound
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

func (b *versionedMemoryBlobStore) StatBlob(ctx context.Context, key string) (*ObjectInfo, error) {
	versions := b.data[key]
	if len(versions) == 0 {
		return nil, ErrNotFound
	}
	return &ObjectInfo{Path: key}, nil
}

func (b *versionedMemoryBlobStore) DeleteBlob(ctx context.Context, key string) error {
	delete(b.data, key)
	return nil
}

func assertObjectKeyAlphabet(t *testing.T, key string) {
	t.Helper()
	for _, r := range key {
		if r == '/' || r == '-' || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			continue
		}
		t.Fatalf("key contains unsupported character %q in %s", r, key)
	}
}
