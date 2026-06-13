package workspace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/minio/minio-go/v7"

	"github.com/fastclaw-ai/fastclaw/internal/config"
)

type BlobStore interface {
	PutBlob(ctx context.Context, key string, r io.Reader, size int64, contentType string) error
	GetBlob(ctx context.Context, key string) (io.ReadCloser, error)
	StatBlob(ctx context.Context, key string) (*ObjectInfo, error)
	DeleteBlob(ctx context.Context, key string) error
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

func (b *LocalBlobStore) PutBlob(ctx context.Context, key string, r io.Reader, _ int64, _ string) error {
	full, err := b.resolve(key)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(full, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(f, r)
	return err
}

func (b *LocalBlobStore) GetBlob(ctx context.Context, key string) (io.ReadCloser, error) {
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

func (b *S3BlobStore) PutBlob(ctx context.Context, key string, r io.Reader, size int64, contentType string) error {
	_, err := b.inner.client.PutObject(ctx, b.inner.bucket, b.inner.withPrefix(key), r, size, minio.PutObjectOptions{
		ContentType: contentType,
	})
	return err
}

func (b *S3BlobStore) GetBlob(ctx context.Context, key string) (io.ReadCloser, error) {
	obj, err := b.inner.client.GetObject(ctx, b.inner.bucket, b.inner.withPrefix(key), minio.GetObjectOptions{})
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

func blobStorageKey(blobID string) string {
	return "ws/blob/" + blobID
}

func snapshotStorageKey(view ViewRef, revision int64) string {
	parts := []string{"ws", "snapshot", string(view.Kind), view.AgentID}
	if view.ProjectID != "" {
		parts = append(parts, view.ProjectID)
	}
	if view.SessionID != "" {
		parts = append(parts, view.SessionID)
	}
	parts = append(parts, fmt.Sprintf("%d", revision))
	return strings.Join(parts, "/")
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
