package workspace

import (
	"context"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/minio/minio-go/v7"

	"github.com/fastclaw-ai/fastclaw/internal/config"
)

type BlobStore interface {
	PutBlob(ctx context.Context, key string, r io.Reader, size int64, contentType string) (*BlobWriteInfo, error)
	GetBlob(ctx context.Context, key, versionID string) (io.ReadCloser, error)
	StatBlob(ctx context.Context, key string) (*ObjectInfo, error)
	DeleteBlob(ctx context.Context, key string) error
}

type BlobWriteInfo struct {
	ETag      string
	VersionID string
	Size      int64
}

func NewConfiguredBlobStore(cfg config.ObjectStoreCfg, localRoot string) (BlobStore, error) {
	switch cfg.Type {
	case "", "local":
		root := cfg.Local.Root
		if root == "" {
			root = localRoot
		}
		return NewLocalBlobStore(root), nil
	case "aws-s3", "cloudflare-r2", "backblaze-b2", "aliyun-oss", "minio", "s3":
		s3cfg := S3Config{
			Endpoint:  cfg.S3.Endpoint,
			Region:    cfg.S3.Region,
			Bucket:    cfg.S3.Bucket,
			Prefix:    cfg.S3.Prefix,
			AccessKey: cfg.S3.AccessKey,
			SecretKey: cfg.S3.SecretKey,
			UseSSL:    cfg.S3.UseSSL,
		}
		if s3cfg.Endpoint == "" {
			ep, err := defaultEndpoint(cfg.Type, s3cfg.Region, cfg.AccountID, cfg.AliyunIntern)
			if err != nil {
				return nil, err
			}
			s3cfg.Endpoint = ep
		}
		if cfg.Type != "minio" && !s3cfg.UseSSL {
			s3cfg.UseSSL = true
		}
		s3, err := NewS3(s3cfg)
		if err != nil {
			return nil, err
		}
		return NewS3BlobStore(s3), nil
	default:
		return nil, fmt.Errorf("workspace: unknown blob store type %q", cfg.Type)
	}
}

func defaultEndpoint(providerType, region, accountID string, aliyunInternal bool) (string, error) {
	switch providerType {
	case "aws-s3":
		if region == "" {
			return "", fmt.Errorf("aws-s3 requires region")
		}
		return "s3." + region + ".amazonaws.com", nil
	case "cloudflare-r2":
		if accountID == "" {
			return "", fmt.Errorf("cloudflare-r2 requires accountId")
		}
		return accountID + ".r2.cloudflarestorage.com", nil
	case "backblaze-b2":
		if region == "" {
			return "", fmt.Errorf("backblaze-b2 requires region (e.g. us-west-004)")
		}
		return "s3." + region + ".backblazeb2.com", nil
	case "aliyun-oss":
		if region == "" {
			return "", fmt.Errorf("aliyun-oss requires region (e.g. cn-hangzhou)")
		}
		if aliyunInternal {
			return "oss-" + region + "-internal.aliyuncs.com", nil
		}
		return "oss-" + region + ".aliyuncs.com", nil
	case "minio", "s3":
		return "", fmt.Errorf("%s backend requires an explicit endpoint", providerType)
	}
	return "", fmt.Errorf("workspace: no endpoint preset for %q", providerType)
}

type LocalBlobStore struct {
	root string
}

func NewLocalBlobStore(root string) *LocalBlobStore {
	return &LocalBlobStore{root: root}
}

func (b *LocalBlobStore) PutBlob(ctx context.Context, key string, r io.Reader, _ int64, _ string) (*BlobWriteInfo, error) {
	full, err := b.resolve(key)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(full, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	written, err := io.Copy(f, r)
	if err != nil {
		return nil, err
	}
	return &BlobWriteInfo{Size: written}, nil
}

func (b *LocalBlobStore) GetBlob(ctx context.Context, key, versionID string) (io.ReadCloser, error) {
	full, err := b.resolve(key)
	if err != nil {
		return nil, err
	}
	rc, err := os.Open(full)
	if os.IsNotExist(err) {
		return nil, ErrNotFound
	}
	return rc, err
}

func (b *LocalBlobStore) StatBlob(ctx context.Context, key string) (*ObjectInfo, error) {
	full, err := b.resolve(key)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(full)
	if os.IsNotExist(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &ObjectInfo{Path: key, Size: info.Size(), ModTime: info.ModTime().UTC()}, nil
}

func (b *LocalBlobStore) DeleteBlob(ctx context.Context, key string) error {
	full, err := b.resolve(key)
	if err != nil {
		return err
	}
	err = os.Remove(full)
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func (b *LocalBlobStore) resolve(key string) (string, error) {
	clean := filepath.Clean("/" + key)
	full := filepath.Join(b.root, clean)
	absRoot, err := filepath.Abs(b.root)
	if err != nil {
		return "", err
	}
	absFull, err := filepath.Abs(full)
	if err != nil {
		return "", err
	}
	if absFull != absRoot && !strings.HasPrefix(absFull, absRoot+string(filepath.Separator)) {
		return "", fmt.Errorf("workspace: blob key %q escapes root", key)
	}
	return absFull, nil
}

type S3BlobStore struct {
	inner *S3
}

func NewS3BlobStore(inner *S3) *S3BlobStore {
	return &S3BlobStore{inner: inner}
}

func (b *S3BlobStore) PutBlob(ctx context.Context, key string, r io.Reader, size int64, contentType string) (*BlobWriteInfo, error) {
	info, err := b.inner.client.PutObject(ctx, b.inner.bucket, b.inner.withPrefix(key), r, size, minio.PutObjectOptions{
		ContentType: contentType,
	})
	if err != nil {
		return nil, err
	}
	return &BlobWriteInfo{
		ETag:      info.ETag,
		VersionID: info.VersionID,
		Size:      info.Size,
	}, nil
}

func (b *S3BlobStore) GetBlob(ctx context.Context, key, versionID string) (io.ReadCloser, error) {
	opts := minio.GetObjectOptions{VersionID: versionID}
	obj, err := b.inner.client.GetObject(ctx, b.inner.bucket, b.inner.withPrefix(key), opts)
	if err != nil {
		return nil, mapS3Err(err)
	}
	if _, statErr := obj.Stat(); statErr != nil {
		obj.Close()
		return nil, mapS3Err(statErr)
	}
	return obj, nil
}

func (b *S3BlobStore) StatBlob(ctx context.Context, key string) (*ObjectInfo, error) {
	info, err := b.inner.client.StatObject(ctx, b.inner.bucket, b.inner.withPrefix(key), minio.StatObjectOptions{})
	if err != nil {
		return nil, mapS3Err(err)
	}
	return &ObjectInfo{Path: key, Size: info.Size, ContentType: info.ContentType, ModTime: info.LastModified.UTC()}, nil
}

func (b *S3BlobStore) DeleteBlob(ctx context.Context, key string) error {
	err := b.inner.client.RemoveObject(ctx, b.inner.bucket, b.inner.withPrefix(key), minio.RemoveObjectOptions{})
	if err != nil && !isS3NotFound(err) {
		return err
	}
	return nil
}

func hashBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func blobStorageKey(scope ScopeRef, logicalPath, fileID string) string {
	parts := workspaceRelativeBlobPathParts(scope, logicalPath)
	parts = append(parts, objectKeySegment(fileID))
	return strings.Join(parts, "/")
}

func snapshotStorageKey(view ViewRef, revision int64) string {
	parts := []string{"workspace-snapshots", objectKeyViewKind(view.Kind)}
	parts = append(parts, workspaceRelativeViewPathParts(view)...)
	parts = append(parts, "revision", fmt.Sprintf("%d", revision), "snapshot")
	return strings.Join(parts, "/")
}

func workspaceRelativeBlobPathParts(scope ScopeRef, logicalPath string) []string {
	logicalPath = normalizeLogicalPath(logicalPath)
	if scope.Kind == ScopeKindAgentRoot && strings.HasPrefix(logicalPath, "skills/") {
		return skillWorkspaceRelativePathParts(scope.AgentID, strings.TrimPrefix(logicalPath, "skills/"))
	}
	return append(workspaceRelativeScopePathParts(scope), objectKeyDirSegments(path.Dir(logicalPath))...)
}

func workspaceRelativeScopePathParts(scope ScopeRef) []string {
	parts := []string{objectKeySegment(scope.AgentID)}
	switch scope.Kind {
	case ScopeKindSession:
		if scope.SessionID != "" {
			parts = append(parts, "sessions", objectKeySegment(scope.SessionID))
		}
	case ScopeKindProjectRoot:
		if scope.ProjectID != "" {
			parts = append(parts, "projects", objectKeySegment(scope.ProjectID))
		}
	case ScopeKindProjectSession:
		if scope.ProjectID != "" {
			parts = append(parts, "projects", objectKeySegment(scope.ProjectID))
		}
		if scope.SessionID != "" {
			parts = append(parts, objectKeySegment(scope.SessionID))
		}
	}
	return parts
}

func workspaceRelativeViewPathParts(view ViewRef) []string {
	parts := []string{objectKeySegment(view.AgentID)}
	switch view.Kind {
	case ViewKindSession:
		if view.SessionID != "" {
			parts = append(parts, "sessions", objectKeySegment(view.SessionID))
		}
	case ViewKindProjectTree:
		if view.ProjectID != "" {
			parts = append(parts, "projects", objectKeySegment(view.ProjectID))
		}
		if view.SessionID != "" {
			parts = append(parts, "sessions", objectKeySegment(view.SessionID))
		}
	}
	return parts
}

func skillWorkspaceRelativePathParts(owner, skillRelPath string) []string {
	parts := []string{objectKeySegment(owner), "skills"}
	return append(parts, objectKeyDirSegments(path.Dir(normalizeLogicalPath(skillRelPath)))...)
}

func objectKeyDirSegments(dir string) []string {
	dir = normalizeLogicalPath(dir)
	if dir == "" || dir == "." {
		return nil
	}
	parts := strings.Split(dir, "/")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if part == "" || part == "." {
			continue
		}
		out = append(out, objectKeySegment(part))
	}
	return out
}

func objectKeyViewKind(kind ViewKind) string {
	return objectKeySegment(strings.ReplaceAll(string(kind), "_", "-"))
}

func objectKeySegment(segment string) string {
	segment = strings.TrimSpace(segment)
	if segment == "" {
		return "empty"
	}
	for _, r := range segment {
		if r > 127 {
			return encodedObjectKeySegment(segment)
		}
	}
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(segment) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			lastDash = false
		case r == '-':
			if !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
		default:
			if !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return encodedObjectKeySegment(segment)
	}
	return out
}

func encodedObjectKeySegment(segment string) string {
	encoded := base32.HexEncoding.WithPadding(base32.NoPadding).EncodeToString([]byte(segment))
	return "u-" + strings.ToLower(encoded)
}

func materializedRoot(base string, view ViewRef, revision int64) string {
	parts := []string{base, string(view.Kind), view.AgentID}
	if view.ProjectID != "" {
		parts = append(parts, view.ProjectID)
	}
	if view.SessionID != "" {
		parts = append(parts, view.SessionID)
	}
	parts = append(parts, fmt.Sprintf("%d", revision))
	return filepath.Join(parts...)
}

func nowUTC() time.Time {
	return time.Now().UTC()
}
