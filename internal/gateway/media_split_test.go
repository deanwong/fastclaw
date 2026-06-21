package gateway

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/workspace"
)

type missingWorkspaceStore struct{}

func (missingWorkspaceStore) Put(context.Context, string, string, string, string, io.Reader, int64, string) error {
	return nil
}

func (missingWorkspaceStore) Get(context.Context, string, string, string, string) (io.ReadCloser, error) {
	return nil, fmt.Errorf("workspace: object not found")
}

func (missingWorkspaceStore) Stat(context.Context, string, string, string, string) (*workspace.ObjectInfo, error) {
	return nil, fmt.Errorf("workspace: object not found")
}

func (missingWorkspaceStore) List(context.Context, string, string, string) ([]workspace.ObjectInfo, error) {
	return nil, nil
}

func (missingWorkspaceStore) Delete(context.Context, string, string, string, string) error {
	return nil
}

func (missingWorkspaceStore) Move(context.Context, string, string, string, string, string) error {
	return nil
}

func (missingWorkspaceStore) SignedURL(context.Context, string, string, string, string, time.Duration) (string, error) {
	return "", nil
}

type mediaMemoryStore struct {
	files map[string][]byte
}

func (s mediaMemoryStore) Put(context.Context, string, string, string, string, io.Reader, int64, string) error {
	return nil
}

func (s mediaMemoryStore) Get(_ context.Context, _, _, _, path string) (io.ReadCloser, error) {
	data, ok := s.files[path]
	if !ok {
		return nil, fmt.Errorf("workspace: object not found")
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

func (s mediaMemoryStore) Stat(context.Context, string, string, string, string) (*workspace.ObjectInfo, error) {
	return nil, fmt.Errorf("workspace: object not found")
}

func (s mediaMemoryStore) List(context.Context, string, string, string) ([]workspace.ObjectInfo, error) {
	return nil, nil
}

func (s mediaMemoryStore) Delete(context.Context, string, string, string, string) error {
	return nil
}

func (s mediaMemoryStore) Move(context.Context, string, string, string, string, string) error {
	return nil
}

func (s mediaMemoryStore) SignedURL(context.Context, string, string, string, string, time.Duration) (string, error) {
	return "", nil
}

func TestSplitMediaFromReplyDowngradesRemoteImageMarkdown(t *testing.T) {
	text, items := splitMediaFromReply(context.Background(), nil, "agent", "", "session",
		"look\n![remote](https://via.placeholder.com/150)\ndone")
	if len(items) != 0 {
		t.Fatalf("items = %d, want 0", len(items))
	}
	if strings.Contains(text, "![") {
		t.Fatalf("text still contains image markdown: %q", text)
	}
	if !strings.Contains(text, "[remote](https://via.placeholder.com/150)") {
		t.Fatalf("text = %q, want remote image downgraded to link", text)
	}
}

func TestSplitMediaFromReplyDowngradesMissingWorkspaceImage(t *testing.T) {
	text, items := splitMediaFromReply(context.Background(), missingWorkspaceStore{}, "agent", "", "session",
		"look\n![painting](painting.png)\ndone")
	if len(items) != 0 {
		t.Fatalf("items = %d, want 0", len(items))
	}
	if strings.Contains(text, "![") {
		t.Fatalf("text still contains image markdown: %q", text)
	}
	if !strings.Contains(text, "[painting](painting.png)") {
		t.Fatalf("text = %q, want missing image downgraded to link", text)
	}
}

func TestSplitMediaFromReplyAttachesMarkdownFileLink(t *testing.T) {
	ws := mediaMemoryStore{files: map[string][]byte{"test.md": []byte("# hello")}}
	text, items := splitMediaFromReply(context.Background(), ws, "agent", "", "session",
		"已更新文件：[test.md](test.md)")
	if len(items) != 1 {
		t.Fatalf("items = %d, want 1", len(items))
	}
	if items[0].Filename != "test.md" || string(items[0].Bytes) != "# hello" {
		t.Fatalf("item = %#v, want test.md bytes", items[0])
	}
	if strings.Contains(text, "[test.md](test.md)") {
		t.Fatalf("text still contains attached file link: %q", text)
	}
}

func TestSplitMediaFromReplyIgnoresProtocolLinks(t *testing.T) {
	ws := mediaMemoryStore{files: map[string][]byte{"team@example.com": []byte("secret")}}
	text, items := splitMediaFromReply(context.Background(), ws, "agent", "", "session",
		"联系：[team](mailto:team@example.com)")
	if len(items) != 0 {
		t.Fatalf("items = %d, want 0", len(items))
	}
	if !strings.Contains(text, "[team](mailto:team@example.com)") {
		t.Fatalf("text = %q, want mailto link preserved", text)
	}
}

func TestExplicitAttachmentExtIncludesTextDeliverables(t *testing.T) {
	for _, path := range []string{"test.md", "notes.txt", "data.csv", "result.json", "events.jsonl"} {
		if !isExplicitAttachmentExt(path) {
			t.Fatalf("%s should be explicit attachment", path)
		}
	}
}

func TestWorkspaceFallbackDoesNotAutoShipMarkdownScratchpads(t *testing.T) {
	if isShippableExt("todo.md") {
		t.Fatal("todo.md should not be auto-shipped by workspace fallback")
	}
}
