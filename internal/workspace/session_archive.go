package workspace

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/config"
	"github.com/fastclaw-ai/fastclaw/internal/logx"
	"github.com/fastclaw-ai/fastclaw/internal/store"
)

type SessionScoper interface {
	SessionScopeDir(agentID, projectID, sessionID string) (string, bool)
}

type SessionArchiveManager struct {
	enabled bool
	idle    time.Duration
	root    string
	st      store.Store
	scoper  SessionScoper
	blobs   BlobStore
	bucket  string
}

type SessionArchiveOptions struct {
	Config        config.SessionArchiveCfg
	WorkspaceRoot string
	Store         store.Store
	Scoper        SessionScoper
	BlobStore     BlobStore
	Bucket        string
}

func NewSessionArchiveManager(opts SessionArchiveOptions) *SessionArchiveManager {
	idleDays := opts.Config.IdleDays
	if idleDays <= 0 {
		idleDays = 7
	}
	return &SessionArchiveManager{
		enabled: opts.Config.Enabled,
		idle:    time.Duration(idleDays) * 24 * time.Hour,
		root:    strings.Trim(strings.TrimSpace(opts.WorkspaceRoot), "/"),
		st:      opts.Store,
		scoper:  opts.Scoper,
		blobs:   opts.BlobStore,
		bucket:  opts.Bucket,
	}
}

func (m *SessionArchiveManager) Enabled() bool {
	return m != nil && m.enabled
}

func (m *SessionArchiveManager) RestoreOnAccess(ctx context.Context, userID, agentID, projectID, sessionID string) error {
	if !m.Enabled() || m.st == nil || m.scoper == nil || m.blobs == nil || sessionID == "" {
		return nil
	}
	logx.Info(ctx, "session archive restore check",
		"userID", userID,
		"agentID", agentID,
		"projectID", projectID,
		"sessionID", sessionID)
	rec, err := m.st.GetSessionArchive(ctx, userID, agentID, sessionID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			logx.Info(ctx, "session archive restore skipped",
				"userID", userID,
				"agentID", agentID,
				"sessionID", sessionID,
				"reason", "archive record not found")
			return nil
		}
		logx.Warn(ctx, "session archive restore lookup failed",
			"userID", userID,
			"agentID", agentID,
			"sessionID", sessionID,
			"error", err)
		return err
	}
	if rec.ArchiveStatus != store.SessionArchiveStatusArchived {
		logx.Info(ctx, "session archive restore skipped",
			"userID", userID,
			"agentID", agentID,
			"sessionID", sessionID,
			"status", rec.ArchiveStatus,
			"reason", "archive status is not archived")
		return nil
	}
	logx.Info(ctx, "session archive restore starting",
		"userID", userID,
		"agentID", agentID,
		"projectID", projectID,
		"sessionID", sessionID,
		"archiveKey", rec.ArchiveKey,
		"archiveBucket", rec.ArchiveBucket)
	return m.restore(ctx, rec, projectID)
}

func (m *SessionArchiveManager) ArchiveIdleSessions(ctx context.Context, limit int) (int, error) {
	if !m.Enabled() || m.st == nil {
		return 0, nil
	}
	candidates, err := m.st.ListSessionArchiveCandidates(ctx, time.Now().UTC().Add(-m.idle), limit)
	if err != nil {
		return 0, err
	}
	done := 0
	var firstErr error
	for _, c := range candidates {
		if err := m.ArchiveSession(ctx, c); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		done++
	}
	return done, firstErr
}

func (m *SessionArchiveManager) ArchiveSession(ctx context.Context, c store.SessionArchiveCandidate) error {
	if !m.Enabled() {
		return errors.New("session archive disabled")
	}
	if m.st == nil || m.scoper == nil || m.blobs == nil {
		return errors.New("session archive manager is not fully configured")
	}
	dir, ok := m.scoper.SessionScopeDir(c.AgentID, c.ProjectID, c.SessionID)
	if !ok {
		return errors.New("session archive scope is unavailable")
	}
	if _, err := os.Stat(dir); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	rec := archiveRecordForCandidate(c, store.SessionArchiveStatusArchiving, m.objectKey(c.UserID, c.AgentID, c.SessionID), m.bucket)
	if err := m.st.SaveSessionArchive(ctx, rec); err != nil {
		return err
	}
	info, err := tarGzipUploadDir(ctx, m.blobs, rec.ArchiveKey, dir)
	if err != nil {
		rec.ArchiveStatus = store.SessionArchiveStatusFailed
		rec.ErrorMessage = err.Error()
		_ = m.st.SaveSessionArchive(ctx, rec)
		return err
	}
	now := time.Now().UTC()
	rec.ArchiveStatus = store.SessionArchiveStatusArchived
	rec.ArchiveSizeBytes = info.Size
	rec.ArchiveSHA256 = info.SHA256
	rec.ArchivedAt = &now
	rec.ErrorMessage = ""
	if err := os.RemoveAll(dir); err != nil {
		rec.ArchiveStatus = store.SessionArchiveStatusFailed
		rec.ErrorMessage = err.Error()
		_ = m.st.SaveSessionArchive(ctx, rec)
		return err
	}
	return m.st.SaveSessionArchive(ctx, rec)
}

func (m *SessionArchiveManager) restore(ctx context.Context, rec *store.SessionArchiveRecord, projectID string) error {
	dir, ok := m.scoper.SessionScopeDir(rec.AgentID, projectID, rec.SessionID)
	if !ok {
		logx.Warn(ctx, "session archive restore scope unavailable",
			"userID", rec.UserID,
			"agentID", rec.AgentID,
			"projectID", projectID,
			"sessionID", rec.SessionID)
		return errors.New("session restore scope is unavailable")
	}
	now := time.Now().UTC()
	rec.ArchiveStatus = store.SessionArchiveStatusRestoring
	rec.ErrorMessage = ""
	if err := m.st.SaveSessionArchive(ctx, rec); err != nil {
		logx.Warn(ctx, "session archive restore state update failed",
			"userID", rec.UserID,
			"agentID", rec.AgentID,
			"sessionID", rec.SessionID,
			"archiveKey", rec.ArchiveKey,
			"error", err)
		return err
	}
	rc, err := m.blobs.GetBlob(ctx, rec.ArchiveKey, "")
	if err != nil {
		rec.ArchiveStatus = store.SessionArchiveStatusArchived
		rec.ErrorMessage = err.Error()
		_ = m.st.SaveSessionArchive(ctx, rec)
		logx.Warn(ctx, "session archive restore blob fetch failed",
			"userID", rec.UserID,
			"agentID", rec.AgentID,
			"sessionID", rec.SessionID,
			"archiveKey", rec.ArchiveKey,
			"archiveBucket", rec.ArchiveBucket,
			"error", err)
		return err
	}
	defer rc.Close()
	if err := untarSessionArchiveToDir(rc, dir); err != nil {
		rec.ArchiveStatus = store.SessionArchiveStatusArchived
		rec.ErrorMessage = err.Error()
		_ = m.st.SaveSessionArchive(ctx, rec)
		logx.Warn(ctx, "session archive restore extract failed",
			"userID", rec.UserID,
			"agentID", rec.AgentID,
			"projectID", projectID,
			"sessionID", rec.SessionID,
			"archiveKey", rec.ArchiveKey,
			"dir", dir,
			"error", err)
		return err
	}
	rec.ArchiveStatus = store.SessionArchiveStatusActive
	rec.RestoredAt = &now
	rec.ErrorMessage = ""
	if err := m.st.SaveSessionArchive(ctx, rec); err != nil {
		logx.Warn(ctx, "session archive restore finalize failed",
			"userID", rec.UserID,
			"agentID", rec.AgentID,
			"sessionID", rec.SessionID,
			"archiveKey", rec.ArchiveKey,
			"error", err)
		return err
	}
	logx.Info(ctx, "session archive restore complete",
		"userID", rec.UserID,
		"agentID", rec.AgentID,
		"projectID", projectID,
		"sessionID", rec.SessionID,
		"archiveKey", rec.ArchiveKey,
		"dir", dir)
	return nil
}

func (m *SessionArchiveManager) objectKey(userID, agentID, sessionID string) string {
	return ArchiveObjectKey(m.root, userID, agentID, sessionID)
}

func archiveRecordForCandidate(c store.SessionArchiveCandidate, status, key, bucket string) *store.SessionArchiveRecord {
	return &store.SessionArchiveRecord{
		SessionID:     c.SessionID,
		AgentID:       c.AgentID,
		UserID:        c.UserID,
		ArchiveStatus: status,
		ArchiveKey:    key,
		ArchiveBucket: bucket,
		LastActiveAt:  c.LastActiveAt,
	}
}

type sessionArchiveWriteInfo struct {
	Size   int64
	SHA256 string
}

func tarGzipUploadDir(ctx context.Context, blobs BlobStore, key, dir string) (sessionArchiveWriteInfo, error) {
	pr, pw := io.Pipe()
	hash := sha256.New()
	counter := &archiveCountingReader{r: io.TeeReader(pr, hash)}
	result := make(chan error, 1)
	var written int64
	go func() {
		info, err := blobs.PutBlob(ctx, key, counter, -1, "application/gzip")
		if info != nil && info.Size > 0 {
			written = info.Size
		} else {
			written = counter.n
		}
		result <- err
	}()
	writeErr := writeTarGzipDir(pw, dir)
	if writeErr != nil {
		_ = pw.CloseWithError(writeErr)
	} else {
		_ = pw.Close()
	}
	uploadErr := <-result
	if writeErr != nil {
		return sessionArchiveWriteInfo{}, writeErr
	}
	if uploadErr != nil {
		return sessionArchiveWriteInfo{}, uploadErr
	}
	return sessionArchiveWriteInfo{Size: written, SHA256: hex.EncodeToString(hash.Sum(nil))}, nil
}

type archiveCountingReader struct {
	r io.Reader
	n int64
}

func (r *archiveCountingReader) Read(p []byte) (int, error) {
	n, err := r.r.Read(p)
	r.n += int64(n)
	return n, err
}

func writeTarGzipDir(w io.Writer, dir string) error {
	gw := gzip.NewWriter(w)
	tw := tar.NewWriter(gw)
	err := filepath.WalkDir(dir, func(p string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if p == dir {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if directFSIsInternalPath(rel) || IsRuntimeOnlyPath(rel) {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !info.Mode().IsRegular() {
			if entry.IsDir() {
				return nil
			}
			return nil
		}
		hdr, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		hdr.Name = rel
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(tw, f)
		closeErr := f.Close()
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	})
	if cerr := tw.Close(); err == nil {
		err = cerr
	}
	if cerr := gw.Close(); err == nil {
		err = cerr
	}
	return err
}

func untarSessionArchiveToDir(r io.Reader, dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	gz, err := gzip.NewReader(r)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := restoreTarEntry(dir, hdr, tr); err != nil {
			return err
		}
	}
}

func restoreTarEntry(root string, hdr *tar.Header, r io.Reader) error {
	name := path.Clean(strings.Trim(hdr.Name, "/"))
	if name == "." || strings.HasPrefix(name, "../") || directFSIsInternalPath(name) || IsRuntimeOnlyPath(name) {
		return nil
	}
	target, err := directFSResolveUserPath(root, name)
	if err != nil {
		return err
	}
	switch hdr.Typeflag {
	case tar.TypeDir:
		return os.MkdirAll(target, 0o755)
	case tar.TypeReg, tar.TypeRegA:
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, os.FileMode(hdr.Mode)&0o777)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(f, r)
		closeErr := f.Close()
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	default:
		return nil
	}
}

func ArchiveObjectKey(workspaceRoot, userID, agentID, sessionID string) string {
	return path.Join(
		archiveObjectPrefix(workspaceRoot),
		directFSEncodeSegment(userID),
		directFSEncodeSegment(agentID),
		"sessions",
		directFSEncodeSegment(sessionID)+".tar.gz",
	)
}

func archiveObjectPrefix(workspaceRoot string) string {
	root := strings.TrimSpace(workspaceRoot)
	if root == "" {
		return ""
	}
	if filepath.IsAbs(root) {
		return filepath.Base(filepath.Clean(root))
	}
	return strings.Trim(root, "/")
}

func validateArchiveConfig(cfg config.SessionArchiveCfg, wsRoot string, blobs BlobStore, scoper SessionScoper) error {
	if !cfg.Enabled {
		return nil
	}
	if strings.TrimSpace(wsRoot) == "" {
		return fmt.Errorf("session archive requires workspace root")
	}
	if blobs == nil {
		return fmt.Errorf("session archive requires object store")
	}
	if scoper == nil {
		return fmt.Errorf("session archive requires directfs workspace store")
	}
	return nil
}
