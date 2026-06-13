package workspace

import (
	"errors"
	"fmt"
	"strings"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

// S3 is the low-level S3-compatible blob backend used by the workspace
// catalog runtime. Logical workspace paths do NOT map onto object keys:
// higher layers generate opaque blob/snapshot keys and pass them through
// withPrefix.
type S3 struct {
	client *minio.Client
	bucket string
	prefix string // prepended to every key; can be "" for bucket root
}

func (s *S3) withPrefix(key string) string {
	key = strings.TrimPrefix(key, "/")
	if s.prefix == "" {
		return key
	}
	if key == "" {
		return s.prefix
	}
	return s.prefix + "/" + key
}

// S3Config holds the bits NewS3 needs. Field naming follows the fastclaw.json
// convention so it round-trips through encoding/json cleanly.
type S3Config struct {
	Endpoint  string `json:"endpoint"`         // e.g. "s3.amazonaws.com", "<acct>.r2.cloudflarestorage.com"
	Region    string `json:"region,omitempty"` // AWS region; "" for R2/MinIO
	Bucket    string `json:"bucket"`           // target bucket
	Prefix    string `json:"prefix,omitempty"` // key prefix; useful for multi-env share
	AccessKey string `json:"accessKey"`
	SecretKey string `json:"secretKey"`
	UseSSL    bool   `json:"useSSL"` // default false — most managed services enforce SSL anyway
}

// NewS3 builds an S3 blob backend. Returns a wrapped error instead of
// panicking so startup can fail cleanly on misconfiguration.
func NewS3(cfg S3Config) (*S3, error) {
	if cfg.Endpoint == "" || cfg.Bucket == "" || cfg.AccessKey == "" || cfg.SecretKey == "" {
		return nil, fmt.Errorf("s3 config requires endpoint/bucket/accessKey/secretKey")
	}
	client, err := minio.New(cfg.Endpoint, &minio.Options{
		Creds:  credentials.NewStaticV4(cfg.AccessKey, cfg.SecretKey, ""),
		Secure: cfg.UseSSL,
		Region: cfg.Region,
	})
	if err != nil {
		return nil, fmt.Errorf("s3 client: %w", err)
	}
	return &S3{
		client: client,
		bucket: cfg.Bucket,
		prefix: strings.Trim(cfg.Prefix, "/"),
	}, nil
}

// mapS3Err normalises minio's errors to our ErrNotFound so callers can do a
// simple errors.Is check without knowing the SDK.
func mapS3Err(err error) error {
	if err == nil {
		return nil
	}
	if isS3NotFound(err) {
		return ErrNotFound
	}
	return err
}

func isS3NotFound(err error) bool {
	errResp := minio.ToErrorResponse(err)
	if errResp.Code == "NoSuchKey" || errResp.Code == "NoSuchObject" || errResp.Code == "NotFound" {
		return true
	}
	// Some providers wrap it differently.
	return errors.Is(err, ErrNotFound) || strings.Contains(strings.ToLower(err.Error()), "not found")
}
