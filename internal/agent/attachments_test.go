package agent

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/fastclaw-ai/fastclaw/internal/workspace"
)

func TestSanitizeAttachmentName(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"report.pdf", "report.pdf"},
		{"../etc/passwd", "passwd"},
		{"../../foo.txt", "foo.txt"},
		{"a/b/c.csv", "c.csv"},
		{`C:\windows\notes.md`, "notes.md"},
		{"..", ""},
		{".", ""},
		{".hiddenrc", "hiddenrc"},
		{"weird\x00name.txt", "weirdname.txt"},
		{"control\x07char.csv", "controlchar.csv"},
		{"  spaced.txt  ", "spaced.txt"},
		{"", ""},
	}
	for _, c := range cases {
		if got := sanitizeAttachmentName(c.in); got != c.want {
			t.Errorf("sanitize(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestSanitizeAttachmentNameTruncates(t *testing.T) {
	long := strings.Repeat("a", 200) + ".pdf"
	got := sanitizeAttachmentName(long)
	if len(got) > maxAttachmentNameLen {
		t.Fatalf("len = %d, want <= %d", len(got), maxAttachmentNameLen)
	}
	if !strings.HasSuffix(got, ".pdf") {
		t.Errorf("extension lost: %q", got)
	}
}

// Regression: byte-slicing a multi-byte UTF-8 stem (e.g. CJK filenames
// at 3 bytes/char) used to chop the last rune in half and leave invalid
// UTF-8 on disk. Truncation must back off to a rune boundary.
func TestSanitizeAttachmentNameUTF8Safe(t *testing.T) {
	stem := strings.Repeat("中", 40) // 120 bytes, well over the 96 cap
	got := sanitizeAttachmentName(stem + ".pdf")
	if !utf8.ValidString(got) {
		t.Errorf("invalid UTF-8 after truncate: %q", got)
	}
	if !strings.HasSuffix(got, ".pdf") {
		t.Errorf("ext lost: %q", got)
	}
	if len(got) > maxAttachmentNameLen {
		t.Errorf("over cap: len=%d", len(got))
	}
}

func TestBuildAttachmentName(t *testing.T) {
	used := map[string]struct{}{}

	// Empty name → historical shape
	if got := buildAttachmentName("", "abc12", 0, ".png", used); got != "image_abc12_0.png" {
		t.Errorf("empty-name fallback = %q", got)
	}

	// Provided name, with extension → preserved
	if got := buildAttachmentName("report.pdf", "abc12", 0, ".pdf", used); got != "report.pdf" {
		t.Errorf("named = %q, want report.pdf", got)
	}
	used["report.pdf"] = struct{}{}

	// Duplicate name → disambiguated with index
	if got := buildAttachmentName("report.pdf", "abc12", 1, ".pdf", used); got != "report-1.pdf" {
		t.Errorf("dup = %q, want report-1.pdf", got)
	}

	// Name without extension picks up the MIME-derived ext
	used2 := map[string]struct{}{}
	if got := buildAttachmentName("notes", "abc12", 0, ".md", used2); got != "notes.md" {
		t.Errorf("ext append = %q, want notes.md", got)
	}

	// Path-escape attempts fall through to sanitize → fallback
	used3 := map[string]struct{}{}
	got := buildAttachmentName("..", "abc12", 0, ".bin", used3)
	if got != "image_abc12_0.bin" {
		t.Errorf("dotdot fallback = %q", got)
	}
}

// Regression: a later attachment hits the disambiguation slot of an
// earlier one. Walk:
//   - i=0  Name="report-1-2.pdf"  → "report-1-2.pdf"
//   - i=1  Name="report-1.pdf"    → "report-1.pdf"
//   - i=2  Name="report-1.pdf"    → dup; candidate "report-1-2.pdf"
//     ALSO dup → token-fallback rescues it as "report-1-tok99-2.pdf"
func TestBuildAttachmentNameSecondaryCollision(t *testing.T) {
	used := map[string]struct{}{}

	n0 := buildAttachmentName("report-1-2.pdf", "tok99", 0, ".pdf", used)
	used[n0] = struct{}{}
	n1 := buildAttachmentName("report-1.pdf", "tok99", 1, ".pdf", used)
	used[n1] = struct{}{}
	n2 := buildAttachmentName("report-1.pdf", "tok99", 2, ".pdf", used)
	used[n2] = struct{}{}

	if n0 != "report-1-2.pdf" || n1 != "report-1.pdf" {
		t.Fatalf("baseline wrong: n0=%q n1=%q", n0, n1)
	}
	if n2 == n0 || n2 == n1 {
		t.Fatalf("collision: n2=%q hit n0=%q or n1=%q", n2, n0, n1)
	}
	if n2 != "report-1-tok99-2.pdf" {
		t.Errorf("n2 = %q, want report-1-tok99-2.pdf", n2)
	}
}

func TestExtFromMIMECoversCommonDocs(t *testing.T) {
	cases := map[string]string{
		"application/pdf":            ".pdf",
		"application/pdf; charset=x": ".pdf",
		"text/plain":                 ".txt",
		"text/markdown":              ".md",
		"text/csv":                   ".csv",
		"application/json":           ".json",
		"application/zip":            ".zip",
		"image/png":                  ".png",
		"image/jpg":                  ".jpg",
		"application/x-unknown-type": "",
	}
	for ct, want := range cases {
		if got := extFromMIME(ct); got != want {
			t.Errorf("extFromMIME(%q) = %q, want %q", ct, got, want)
		}
	}
}

func TestDecodeDataURLEnforcesSizeCap(t *testing.T) {
	// Build a base64-encoded payload that exceeds maxAttachmentBytes.
	huge := make([]byte, maxAttachmentBytes+1)
	url := "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(huge)
	if _, _, err := decodeDataURL(url); err == nil {
		t.Fatal("expected size-cap error, got nil")
	}
}

func TestDecodeDataURLPDF(t *testing.T) {
	payload := []byte("%PDF-1.4 hello")
	url := "data:application/pdf;base64," + base64.StdEncoding.EncodeToString(payload)
	data, ext, err := decodeDataURL(url)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if string(data) != string(payload) {
		t.Errorf("body mismatch")
	}
	if ext != ".pdf" {
		t.Errorf("ext = %q, want .pdf", ext)
	}
}

func TestWriteSessionAttachmentsFailsBeforeCacheWhenStorePutFails(t *testing.T) {
	errPut := errors.New("put failed")
	store := &attachmentFailingStore{err: errPut}
	agent := &Agent{
		name:           "agent-1",
		agentID:        "agent-1",
		workspaceStore: store,
		workspacePath:  t.TempDir(),
	}
	payload := []byte("hello")
	dataURL := "data:text/plain;base64," + base64.StdEncoding.EncodeToString(payload)

	paths, err := agent.WriteSessionAttachments(context.Background(), "session-1", "", []Attachment{{URL: dataURL, Name: "note.txt"}})
	if err == nil {
		t.Fatal("WriteSessionAttachments succeeded with failing workspace store")
	}
	if len(paths) != 0 {
		t.Fatalf("paths = %v, want none", paths)
	}
	if entries, readErr := os.ReadDir(agent.workspacePath); readErr != nil {
		t.Fatalf("ReadDir cache: %v", readErr)
	} else if len(entries) != 0 {
		t.Fatalf("cache entries = %d, want none", len(entries))
	}
	if store.puts != 1 {
		t.Fatalf("store puts = %d, want 1", store.puts)
	}
}

func TestWriteSessionAttachmentsFailsWhenEveryAttachmentDecodeFails(t *testing.T) {
	agent := &Agent{
		name:          "agent-1",
		agentID:       "agent-1",
		workspacePath: t.TempDir(),
	}

	paths, err := agent.WriteSessionAttachments(context.Background(), "session-1", "", []Attachment{
		{URL: "file:///tmp/not-allowed.png", Name: "bad.png"},
	})
	if err == nil {
		t.Fatal("WriteSessionAttachments succeeded with only failed attachments")
	}
	if len(paths) != 0 {
		t.Fatalf("paths = %v, want none", paths)
	}
}

func TestWriteSessionAttachmentsRollsBackPreviousStoreWrites(t *testing.T) {
	store := &attachmentFailingStore{
		err:         errors.New("second put failed"),
		failPutPath: "second.txt",
		objects:     map[string][]byte{},
	}
	agent := &Agent{
		name:           "agent-1",
		agentID:        "agent-1",
		workspaceStore: store,
		workspacePath:  t.TempDir(),
	}
	payload := "data:text/plain;base64," + base64.StdEncoding.EncodeToString([]byte("hello"))

	paths, err := agent.WriteSessionAttachments(context.Background(), "session-1", "", []Attachment{
		{URL: payload, Name: "first.txt"},
		{URL: payload, Name: "second.txt"},
	})
	if err == nil {
		t.Fatal("WriteSessionAttachments succeeded with failing second put")
	}
	if len(paths) != 0 {
		t.Fatalf("paths = %v, want none", paths)
	}
	if len(store.objects) != 0 {
		t.Fatalf("objects = %#v, want rollback to remove all", store.objects)
	}
	if entries, readErr := os.ReadDir(agent.workspacePath); readErr != nil {
		t.Fatalf("ReadDir cache: %v", readErr)
	} else if len(entries) != 0 {
		t.Fatalf("cache entries = %d, want none", len(entries))
	}
	if store.deletes != 1 {
		t.Fatalf("store deletes = %d, want 1", store.deletes)
	}
}

func TestWriteSessionAttachmentsKeepsExistingQuotaSubject(t *testing.T) {
	store := &attachmentFailingStore{objects: map[string][]byte{}}
	agent := &Agent{
		name:           "agent-1",
		agentID:        "agent-1",
		ownerUserID:    "owner-user",
		workspaceStore: store,
		workspacePath:  t.TempDir(),
	}
	payload := "data:text/plain;base64," + base64.StdEncoding.EncodeToString([]byte("hello"))
	ctx := workspace.WithQuotaSubject(context.Background(), workspace.QuotaSubject{
		UserID:    "chatter-user",
		AgentID:   "agent-1",
		ProjectID: "project-1",
		SessionID: "session-1",
	})

	if _, err := agent.WriteSessionAttachments(ctx, "session-1", "project-1", []Attachment{{URL: payload, Name: "note.txt"}}); err != nil {
		t.Fatalf("WriteSessionAttachments: %v", err)
	}
	if len(store.subjects) != 1 {
		t.Fatalf("captured subjects = %d, want 1", len(store.subjects))
	}
	if got := store.subjects[0].UserID; got != "chatter-user" {
		t.Fatalf("quota subject user = %q, want chatter-user", got)
	}
}

type attachmentFailingStore struct {
	err         error
	failPutPath string
	objects     map[string][]byte
	puts        int
	deletes     int
	subjects    []workspace.QuotaSubject
}

func (s *attachmentFailingStore) Put(ctx context.Context, agentID, projectID, sessionID, path string, r io.Reader, size int64, contentType string) error {
	s.puts++
	if subject, ok := workspace.QuotaSubjectFromContext(ctx); ok {
		s.subjects = append(s.subjects, subject)
	}
	if s.failPutPath == "" || path == s.failPutPath {
		return s.err
	}
	if s.objects != nil {
		data, err := io.ReadAll(r)
		if err != nil {
			return err
		}
		s.objects[path] = data
	}
	return nil
}

func (s *attachmentFailingStore) Get(ctx context.Context, agentID, projectID, sessionID, path string) (io.ReadCloser, error) {
	if data, ok := s.objects[path]; ok {
		return io.NopCloser(bytes.NewReader(data)), nil
	}
	return nil, workspace.ErrNotFound
}

func (s *attachmentFailingStore) Stat(ctx context.Context, agentID, projectID, sessionID, path string) (*workspace.ObjectInfo, error) {
	if data, ok := s.objects[path]; ok {
		return &workspace.ObjectInfo{Path: path, Size: int64(len(data))}, nil
	}
	return nil, workspace.ErrNotFound
}

func (s *attachmentFailingStore) List(ctx context.Context, agentID, projectID, sessionID string) ([]workspace.ObjectInfo, error) {
	return nil, nil
}

func (s *attachmentFailingStore) Delete(ctx context.Context, agentID, projectID, sessionID, path string) error {
	s.deletes++
	delete(s.objects, path)
	return nil
}

func (s *attachmentFailingStore) Move(ctx context.Context, agentID, fromProjectID, fromSessionID, toProjectID, toSessionID string) error {
	return nil
}

func (s *attachmentFailingStore) SignedURL(ctx context.Context, agentID, projectID, sessionID, path string, ttl time.Duration) (string, error) {
	return "", workspace.ErrSignedURLUnsupported
}

// Compile-time sanity: decodeAttachment honors data URLs without a ctx.
var _ = context.Background
