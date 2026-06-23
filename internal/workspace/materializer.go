package workspace

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	retainSnapshotsPerView = 3
	materializedReadyFile  = ".fastclaw-materialized-ready"
	sessionMarkerFile      = ".session-marker"
)

type Materializer struct {
	root    string
	service *FileService
}

func NewMaterializer(root string, service *FileService) *Materializer {
	return &Materializer{root: root, service: service}
}

func (m *Materializer) Materialize(ctx context.Context, view ViewRef) (string, int64, error) {
	revision, err := m.currentRevision(ctx, view)
	if err != nil {
		return "", 0, err
	}
	root := materializedRoot(m.root, view, revision)
	if m.materializedReady(root) {
		return root, revision, nil
	}
	if info, err := os.Stat(root); err == nil && !info.IsDir() {
		return "", 0, err
	} else if err != nil && !os.IsNotExist(err) {
		return "", 0, err
	}
	if err := os.MkdirAll(filepath.Dir(root), 0o755); err != nil {
		return "", 0, err
	}
	if err := m.hydrateFromSnapshot(ctx, view, revision, root); err == nil {
		return root, revision, nil
	}
	if err := m.materializeFromCatalog(ctx, view, root); err != nil {
		return "", 0, err
	}
	if err := m.writeSnapshot(ctx, view, revision, root); err != nil {
		return "", 0, err
	}
	return root, revision, nil
}

func (m *Materializer) currentRevision(ctx context.Context, view ViewRef) (int64, error) {
	rev, err := m.service.CurrentViewRevision(ctx, view)
	if err != nil {
		return 0, err
	}
	return rev.Revision, nil
}

func (m *Materializer) materializeFromCatalog(ctx context.Context, view ViewRef, root string) error {
	_, files, err := m.service.ListView(ctx, view)
	if err != nil {
		return err
	}
	tmpRoot, err := createMaterializeTempRoot(root)
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpRoot)
	for _, file := range files {
		rel := materializedPathForFile(&file, view)
		if !ShouldPersistPathToCatalog(rel) {
			continue
		}
		rc, err := m.openByRecord(ctx, &file)
		if err != nil {
			return err
		}
		target := filepath.Join(tmpRoot, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			rc.Close()
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			rc.Close()
			return err
		}
		_, copyErr := io.Copy(out, rc)
		rc.Close()
		closeErr := out.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
	}
	if m.materializedReady(root) {
		return nil
	}
	if err := os.RemoveAll(root); err != nil && !os.IsNotExist(err) {
		return err
	}
	_ = os.Remove(materializedReadyPath(root))
	if err := os.Rename(tmpRoot, root); err != nil {
		if m.materializedReady(root) {
			return nil
		}
		return err
	}
	return m.markMaterializedReady(root)
}

func (m *Materializer) hydrateFromSnapshot(ctx context.Context, view ViewRef, revision int64, root string) error {
	snap, err := m.service.catalog.latestSnapshot(ctx, view)
	if err != nil {
		return err
	}
	if snap.Revision != revision {
		return ErrNotFound
	}
	rc, err := m.service.blobs.GetBlob(ctx, snap.StorageKey, "")
	if err != nil {
		return err
	}
	defer rc.Close()
	tmpRoot, err := createMaterializeTempRoot(root)
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpRoot)
	if err := untarGzipToDir(rc, tmpRoot); err != nil {
		return err
	}
	if m.materializedReady(root) {
		return nil
	}
	if err := os.RemoveAll(root); err != nil && !os.IsNotExist(err) {
		return err
	}
	_ = os.Remove(materializedReadyPath(root))
	if err := os.Rename(tmpRoot, root); err != nil {
		if m.materializedReady(root) {
			return nil
		}
		return err
	}
	return m.markMaterializedReady(root)
}

func (m *Materializer) materializedReady(root string) bool {
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		return false
	}
	info, err := os.Stat(materializedReadyPath(root))
	return err == nil && !info.IsDir()
}

func (m *Materializer) markMaterializedReady(root string) error {
	return os.WriteFile(materializedReadyPath(root), []byte("ok\n"), 0o644)
}

func materializedReadyPath(root string) string {
	return root + materializedReadyFile
}

// IsMaterializedInternalFile reports whether rel is an implementation marker
// from a materialized workspace cache. These files are never user workspace
// content and must not be archived or synced back into the catalog.
func IsMaterializedInternalFile(rel string) bool {
	switch filepath.ToSlash(rel) {
	case materializedReadyFile, sessionMarkerFile:
		return true
	default:
		return false
	}
}

func (m *Materializer) writeSnapshot(ctx context.Context, view ViewRef, revision int64, root string) error {
	key := snapshotStorageKey(view, revision)
	data, err := tarGzipDir(root)
	if err != nil {
		return err
	}
	if _, err := m.service.blobs.PutBlob(ctx, key, bytes.NewReader(data), int64(len(data)), "application/gzip"); err != nil {
		return err
	}
	return m.service.catalog.upsertSnapshot(ctx, view, revision, key, int64(len(data)))
}

func (m *Materializer) pruneOldArtifacts(ctx context.Context, view ViewRef, keep int) error {
	if keep <= 0 {
		return nil
	}
	snaps, err := m.service.catalog.listSnapshots(ctx, view)
	if err != nil {
		return err
	}
	for i, snap := range snaps {
		if i < keep {
			continue
		}
		root := materializedRoot(m.root, view, snap.Revision)
		if !m.materializedReady(root) {
			continue
		}
		if err := m.service.blobs.DeleteBlob(ctx, snap.StorageKey); err != nil {
			return err
		}
		if err := m.service.catalog.deleteSnapshot(ctx, view, snap.Revision); err != nil {
			return err
		}
		_ = os.RemoveAll(root)
		_ = os.Remove(materializedReadyPath(root))
	}
	return nil
}

func tarGzipDir(root string) ([]byte, error) {
	var buf bytes.Buffer
	gzw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gzw)
	err := filepath.Walk(root, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		name := filepath.ToSlash(rel)
		if !ShouldPersistPathToCatalog(name) {
			if info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil
		}
		hdr, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		hdr.Name = name
		if info.IsDir() {
			hdr.Name += "/"
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		_, err = io.Copy(tw, f)
		closeErr := f.Close()
		if err != nil {
			return err
		}
		return closeErr
	})
	if err != nil {
		_ = tw.Close()
		_ = gzw.Close()
		return nil, err
	}
	if err := tw.Close(); err != nil {
		_ = gzw.Close()
		return nil, err
	}
	if err := gzw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func untarGzipToDir(r io.Reader, root string) error {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	gzr, err := gzip.NewReader(r)
	if err != nil {
		return err
	}
	defer gzr.Close()
	tr := tar.NewReader(gzr)
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if !ShouldPersistPathToCatalog(hdr.Name) {
			continue
		}
		target := filepath.Join(root, filepath.FromSlash(hdr.Name))
		absTarget, err := filepath.Abs(target)
		if err != nil {
			return err
		}
		if absTarget != absRoot && !strings.HasPrefix(absTarget, absRoot+string(filepath.Separator)) {
			return errors.New("workspace: snapshot entry escapes root")
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(absTarget, 0o755); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := os.MkdirAll(filepath.Dir(absTarget), 0o755); err != nil {
				return err
			}
			f, err := os.OpenFile(absTarget, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, os.FileMode(hdr.Mode))
			if err != nil {
				return err
			}
			_, err = io.Copy(f, tr)
			closeErr := f.Close()
			if err != nil {
				return err
			}
			if closeErr != nil {
				return closeErr
			}
		}
	}
}

func (m *Materializer) openByRecord(ctx context.Context, file *FileRecord) (io.ReadCloser, error) {
	_, blob, err := m.service.GetFile(ctx, file.ID)
	if err != nil {
		return nil, err
	}
	return m.service.blobs.GetBlob(ctx, blob.StorageKey, blob.BackendVersionID)
}

func createMaterializeTempRoot(root string) (string, error) {
	parent := filepath.Dir(root)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return "", err
	}
	pattern := fmt.Sprintf("%s.tmp.%s.%d.*", filepath.Base(root), resolvedNodeID(), os.Getpid())
	return os.MkdirTemp(parent, pattern+time.Now().UTC().Format("20060102150405"))
}
