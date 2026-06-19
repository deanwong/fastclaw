package skills

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/workspace"
)

func TestPublishSkillBundleStoresArchiveAndManifest(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	skillDir := filepath.Join(root, "demo")
	if err := os.MkdirAll(filepath.Join(skillDir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("# demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "assets", "logo.txt"), []byte("logo"), 0o644); err != nil {
		t.Fatal(err)
	}
	ws := newSkillMemoryStore()
	manifest, err := PublishSkillBundle(ctx, ws, "owner-1", "demo", root, BundleSource{Type: "test"})
	if err != nil {
		t.Fatalf("PublishSkillBundle: %v", err)
	}
	if manifest.FileCount != 2 {
		t.Fatalf("FileCount = %d, want 2", manifest.FileCount)
	}
	if len(ws.objects) != 2 {
		t.Fatalf("stored objects = %d, want 2: %#v", len(ws.objects), ws.objects)
	}
	for _, path := range []string{"skill-bundles/demo/bundle.tar.gz", "skill-bundles/demo/manifest.json"} {
		if _, ok := ws.objects[ws.key("owner-1", "", "", path)]; !ok {
			t.Fatalf("missing %s", path)
		}
	}
}

func TestPublishSkillBundleCleansArchiveWhenManifestPutFails(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	skillDir := filepath.Join(root, "demo")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("# demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ws := newSkillMemoryStore()
	ws.failPutPath = "skill-bundles/demo/manifest.json"
	if _, err := PublishSkillBundle(ctx, ws, "owner-1", "demo", root, BundleSource{Type: "test"}); err == nil {
		t.Fatal("PublishSkillBundle succeeded with failing manifest put")
	}
	if _, ok := ws.objects[ws.key("owner-1", "", "", "skill-bundles/demo/bundle.tar.gz")]; ok {
		t.Fatal("bundle archive should be cleaned when manifest put fails")
	}
}

func TestDeleteSkillRemovesBundleAndDraftObjects(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	ws := newSkillMemoryStore()
	if _, err := WriteSkillDraftFile(ctx, ws, "owner-1", "demo", root, "SKILL.md", []byte("# demo\n")); err != nil {
		t.Fatalf("WriteSkillDraftFile: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(root, "demo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "demo", "SKILL.md"), []byte("# demo\npublished"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := PublishSkillBundle(ctx, ws, "owner-1", "demo", root, BundleSource{Type: "test"}); err != nil {
		t.Fatalf("PublishSkillBundle: %v", err)
	}

	if err := DeleteSkill(ctx, ws, "owner-1", "demo"); err != nil {
		t.Fatalf("DeleteSkill: %v", err)
	}
	for _, path := range []string{
		"skill-bundles/demo/bundle.tar.gz",
		"skill-bundles/demo/manifest.json",
		"skill-drafts/demo/draft.json",
		"skill-drafts/demo/files/SKILL.md",
	} {
		if _, ok := ws.objects[ws.key("owner-1", "", "", path)]; ok {
			t.Fatalf("%s still exists after DeleteSkill", path)
		}
	}
}

func TestHydrateSkillBundlesRestoresTree(t *testing.T) {
	ctx := context.Background()
	srcRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(srcRoot, "demo", "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcRoot, "demo", "SKILL.md"), []byte("# demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcRoot, "demo", "assets", "logo.txt"), []byte("logo"), 0o644); err != nil {
		t.Fatal(err)
	}
	ws := newSkillMemoryStore()
	if _, err := PublishSkillBundle(ctx, ws, "owner-1", "demo", srcRoot, BundleSource{Type: "test"}); err != nil {
		t.Fatal(err)
	}
	dstRoot := t.TempDir()
	if err := HydrateSkillBundles(ctx, ws, "owner-1", dstRoot); err != nil {
		t.Fatalf("HydrateSkillBundles: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dstRoot, "demo", "assets", "logo.txt"))
	if err != nil {
		t.Fatalf("hydrated file missing: %v", err)
	}
	if string(data) != "logo" {
		t.Fatalf("hydrated file = %q", string(data))
	}
	if _, err := os.Stat(filepath.Join(dstRoot, "demo", localManifestName)); err != nil {
		t.Fatalf("local manifest missing: %v", err)
	}
}

func TestReadSkillDraftPrefersLocalDraftOverRemoteHydrate(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	ws := newSkillMemoryStore()
	if _, err := WriteSkillDraftFile(ctx, ws, "owner-1", "demo", root, "SKILL.md", []byte("# demo\nremote")); err != nil {
		t.Fatalf("WriteSkillDraftFile: %v", err)
	}
	localDraft := filepath.Join(draftFilesDir(root, "demo"), "SKILL.md")
	if err := os.WriteFile(localDraft, []byte("# demo\nlocal"), 0o644); err != nil {
		t.Fatal(err)
	}
	data, _, err := ReadSkillDraftOrPublishedFile(ctx, ws, "owner-1", "demo", root, "SKILL.md")
	if err != nil {
		t.Fatalf("ReadSkillDraftOrPublishedFile: %v", err)
	}
	if string(data) != "# demo\nlocal" {
		t.Fatalf("read content = %q, want local draft", string(data))
	}
}

func TestPublishSkillBundleRejectsTooManyFiles(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	skillDir := filepath.Join(root, "demo")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < MaxSkillFileCount+1; i++ {
		name := filepath.Join(skillDir, "f"+strconv.Itoa(i)+".txt")
		if i == 0 {
			name = filepath.Join(skillDir, "SKILL.md")
		}
		if err := os.WriteFile(name, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := PublishSkillBundle(ctx, nil, "", "demo", root, BundleSource{Type: "test"}); err == nil || !strings.Contains(err.Error(), "too many files") {
		t.Fatalf("PublishSkillBundle error = %v, want too many files", err)
	}
}
func TestPublishSkillDraftPublishesBundle(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	ws := newSkillMemoryStore()
	if _, err := WriteSkillDraftFile(ctx, ws, "owner-1", "demo", root, "SKILL.md", []byte("# demo\nfrom draft")); err != nil {
		t.Fatalf("WriteSkillDraftFile: %v", err)
	}
	manifest, err := PublishSkillDraft(ctx, ws, "owner-1", "demo", root, BundleSource{Type: "publish"})
	if err != nil {
		t.Fatalf("PublishSkillDraft: %v", err)
	}
	if manifest.FileCount != 1 {
		t.Fatalf("FileCount = %d, want 1", manifest.FileCount)
	}
	data, err := os.ReadFile(filepath.Join(root, "demo", "SKILL.md"))
	if err != nil {
		t.Fatalf("published local skill missing: %v", err)
	}
	if !strings.Contains(string(data), "from draft") {
		t.Fatalf("published content mismatch: %s", string(data))
	}
	if _, ok := ws.objects[ws.key("owner-1", "", "", "skill-drafts/demo/files/SKILL.md")]; ok {
		t.Fatalf("draft file should be deleted after publish")
	}
	if _, ok := ws.objects[ws.key("owner-1", "", "", "skill-bundles/demo/bundle.tar.gz")]; !ok {
		t.Fatalf("bundle missing after publish")
	}
}

func TestPublishSkillDraftFromAnotherNodeKeepsUneditedFiles(t *testing.T) {
	ctx := context.Background()
	nodeA := t.TempDir()
	if err := os.MkdirAll(filepath.Join(nodeA, "demo", "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nodeA, "demo", "SKILL.md"), []byte("# demo\nold"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nodeA, "demo", "assets", "logo.txt"), []byte("logo"), 0o644); err != nil {
		t.Fatal(err)
	}
	ws := newSkillMemoryStore()
	if _, err := PublishSkillBundle(ctx, ws, "owner-1", "demo", nodeA, BundleSource{Type: "test"}); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteSkillDraftFile(ctx, ws, "owner-1", "demo", nodeA, "SKILL.md", []byte("# demo\nnew")); err != nil {
		t.Fatalf("WriteSkillDraftFile: %v", err)
	}

	nodeB := t.TempDir()
	if _, err := PublishSkillDraft(ctx, ws, "owner-1", "demo", nodeB, BundleSource{Type: "publish"}); err != nil {
		t.Fatalf("PublishSkillDraft on node B: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(nodeB, "demo", "SKILL.md")); err != nil {
		t.Fatalf("published SKILL.md missing: %v", err)
	} else if !strings.Contains(string(data), "new") {
		t.Fatalf("published SKILL.md mismatch: %s", string(data))
	}
	if data, err := os.ReadFile(filepath.Join(nodeB, "demo", "assets", "logo.txt")); err != nil {
		t.Fatalf("unedited asset missing after cross-node publish: %v", err)
	} else if string(data) != "logo" {
		t.Fatalf("asset content mismatch: %q", string(data))
	}
}

type skillMemoryObject struct {
	path        string
	content     []byte
	contentType string
	modTime     time.Time
}

type skillMemoryStore struct {
	objects     map[string]skillMemoryObject
	failPutPath string
}

func newSkillMemoryStore() *skillMemoryStore {
	return &skillMemoryStore{objects: map[string]skillMemoryObject{}}
}

func (s *skillMemoryStore) key(agentID, projectID, sessionID, path string) string {
	return agentID + "\x00" + projectID + "\x00" + sessionID + "\x00" + path
}

func (s *skillMemoryStore) Put(ctx context.Context, agentID, projectID, sessionID, path string, r io.Reader, size int64, contentType string) error {
	if s.failPutPath != "" && path == s.failPutPath {
		return errors.New("forced put failure")
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	s.objects[s.key(agentID, projectID, sessionID, path)] = skillMemoryObject{
		path:        path,
		content:     data,
		contentType: contentType,
		modTime:     time.Now().UTC(),
	}
	return nil
}

func (s *skillMemoryStore) Get(ctx context.Context, agentID, projectID, sessionID, path string) (io.ReadCloser, error) {
	obj, ok := s.objects[s.key(agentID, projectID, sessionID, path)]
	if !ok {
		return nil, workspace.ErrNotFound
	}
	return io.NopCloser(bytes.NewReader(obj.content)), nil
}

func (s *skillMemoryStore) Stat(ctx context.Context, agentID, projectID, sessionID, path string) (*workspace.ObjectInfo, error) {
	obj, ok := s.objects[s.key(agentID, projectID, sessionID, path)]
	if !ok {
		return nil, workspace.ErrNotFound
	}
	return &workspace.ObjectInfo{Path: obj.path, Size: int64(len(obj.content)), ContentType: obj.contentType, ModTime: obj.modTime}, nil
}

func (s *skillMemoryStore) List(ctx context.Context, agentID, projectID, sessionID string) ([]workspace.ObjectInfo, error) {
	prefix := s.key(agentID, projectID, sessionID, "")
	out := make([]workspace.ObjectInfo, 0)
	for key, obj := range s.objects {
		if strings.HasPrefix(key, prefix) {
			out = append(out, workspace.ObjectInfo{Path: obj.path, Size: int64(len(obj.content)), ContentType: obj.contentType, ModTime: obj.modTime})
		}
	}
	return out, nil
}

func (s *skillMemoryStore) Delete(ctx context.Context, agentID, projectID, sessionID, path string) error {
	delete(s.objects, s.key(agentID, projectID, sessionID, path))
	return nil
}

func (s *skillMemoryStore) Move(ctx context.Context, agentID, fromProjectID, fromSessionID, toProjectID, toSessionID string) error {
	return nil
}

func (s *skillMemoryStore) SignedURL(ctx context.Context, agentID, projectID, sessionID, path string, ttl time.Duration) (string, error) {
	return "", workspace.ErrSignedURLUnsupported
}
