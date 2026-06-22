package skills

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/logx"
	"github.com/fastclaw-ai/fastclaw/internal/workspace"
)

const (
	skillBundlesKeyPrefix = "skill-bundles"
	skillDraftsKeyPrefix  = "skill-drafts"
	localManifestName     = ".fastclaw-skill-manifest.json"

	MaxSkillArchiveBytes  int64 = 64 << 20
	MaxSkillUnpackedBytes int64 = 256 << 20
	MaxSkillFileBytes     int64 = 32 << 20
	MaxSkillMDBytes       int64 = 5 << 20
	MaxSkillFileCount           = 15000
	MaxSkillPathBytes           = 512
)

// BundleSource records where the published archive came from.
type BundleSource struct {
	Type    string `json:"type"`
	Version string `json:"version,omitempty"`
}

// BundleManifest is the backend-generated source of truth for one
// published runtime skill bundle.
type BundleManifest struct {
	SchemaVersion int          `json:"schema_version"`
	Name          string       `json:"name"`
	Format        string       `json:"format"`
	BundlePath    string       `json:"bundle_path"`
	BundleSHA256  string       `json:"bundle_sha256"`
	BundleBytes   int64        `json:"bundle_bytes"`
	UnpackedBytes int64        `json:"unpacked_bytes"`
	FileCount     int          `json:"file_count"`
	SkillMDSHA256 string       `json:"skill_md_sha256"`
	Source        BundleSource `json:"source"`
	CreatedAt     time.Time    `json:"created_at"`
}

type draftManifest struct {
	SchemaVersion int       `json:"schema_version"`
	Name          string    `json:"name"`
	Generation    int64     `json:"generation"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

func bundleManifestKey(skillName string) string {
	return skillBundlesKeyPrefix + "/" + skillName + "/manifest.json"
}

func bundleArchiveKey(skillName string) string {
	return skillBundlesKeyPrefix + "/" + skillName + "/bundle.tar.gz"
}

func draftManifestKey(skillName string) string {
	return skillDraftsKeyPrefix + "/" + skillName + "/draft.json"
}

func draftFileKey(skillName, rel string) string {
	return skillDraftsKeyPrefix + "/" + skillName + "/files/" + filepath.ToSlash(rel)
}

func draftFilesPrefix(skillName string) string {
	return skillDraftsKeyPrefix + "/" + skillName + "/files/"
}

func draftRootForSkillsDir(rootDir string) string {
	return filepath.Join(filepath.Dir(rootDir), ".skill-drafts")
}

func draftFilesDir(rootDir, skillName string) string {
	return filepath.Join(draftRootForSkillsDir(rootDir), skillName, "files")
}

func validateRelativePath(rel string) (string, error) {
	rel = filepath.ToSlash(strings.TrimSpace(rel))
	rel = strings.TrimPrefix(rel, "/")
	if len(rel) > MaxSkillPathBytes {
		return "", fmt.Errorf("relative path too long: %d bytes > %d", len(rel), MaxSkillPathBytes)
	}
	clean := filepath.Clean(filepath.FromSlash(rel))
	if clean == "." || clean == "" {
		return "", fmt.Errorf("empty relative path")
	}
	if filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("unsafe relative path %q", rel)
	}
	return clean, nil
}

func copyDir(src, dst string) error {
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory", src)
	}
	if err := os.RemoveAll(dst); err != nil {
		return err
	}
	return filepath.Walk(src, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return os.MkdirAll(dst, 0o755)
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, info.Mode().Perm())
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			in.Close()
			return err
		}
		out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, info.Mode().Perm())
		if err != nil {
			in.Close()
			return err
		}
		if _, err := io.Copy(out, in); err != nil {
			out.Close()
			in.Close()
			return err
		}
		if err := out.Close(); err != nil {
			in.Close()
			return err
		}
		return in.Close()
	})
}

func buildSkillArchive(skillDir, skillName string, source BundleSource) (archivePath string, manifest BundleManifest, cleanup func(), err error) {
	info, err := os.Stat(skillDir)
	if err != nil {
		return "", BundleManifest{}, nil, fmt.Errorf("stat skill dir %s: %w", skillDir, err)
	}
	if !info.IsDir() {
		return "", BundleManifest{}, nil, fmt.Errorf("skill path %s is not a directory", skillDir)
	}
	if _, err := os.Stat(filepath.Join(skillDir, "SKILL.md")); err != nil {
		return "", BundleManifest{}, nil, fmt.Errorf("skill %s missing SKILL.md: %w", skillName, err)
	}

	tmp, err := os.CreateTemp("", "fastclaw-skill-*.tar.gz")
	if err != nil {
		return "", BundleManifest{}, nil, err
	}
	tmpName := tmp.Name()
	cleanup = func() { _ = os.Remove(tmpName) }
	defer func() {
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
		}
	}()

	h := sha256.New()
	mw := io.MultiWriter(tmp, h)
	gz := gzip.NewWriter(mw)
	tw := tar.NewWriter(gz)

	var files []string
	if err := filepath.Walk(skillDir, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if info.IsDir() {
			return nil
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil
		}
		rel, err := filepath.Rel(skillDir, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == localManifestName {
			return nil
		}
		if len(rel) > MaxSkillPathBytes {
			return fmt.Errorf("skill %s path %s too long: %d bytes > %d", skillName, rel, len(rel), MaxSkillPathBytes)
		}
		if info.Size() > MaxSkillFileBytes {
			return fmt.Errorf("skill %s file %s too large: %d bytes > %d", skillName, rel, info.Size(), MaxSkillFileBytes)
		}
		if rel == "SKILL.md" && info.Size() > MaxSkillMDBytes {
			return fmt.Errorf("skill %s SKILL.md too large: %d bytes > %d", skillName, info.Size(), MaxSkillMDBytes)
		}
		files = append(files, rel)
		return nil
	}); err != nil {
		return "", BundleManifest{}, nil, err
	}
	if len(files) > MaxSkillFileCount {
		return "", BundleManifest{}, nil, fmt.Errorf("skill %s has too many files: %d > %d", skillName, len(files), MaxSkillFileCount)
	}
	sort.Strings(files)

	var unpacked int64
	var skillMDHash string
	for _, rel := range files {
		path := filepath.Join(skillDir, filepath.FromSlash(rel))
		info, statErr := os.Stat(path)
		if statErr != nil {
			return "", BundleManifest{}, nil, statErr
		}
		hdr, hdrErr := tar.FileInfoHeader(info, "")
		if hdrErr != nil {
			return "", BundleManifest{}, nil, hdrErr
		}
		hdr.Name = rel
		hdr.ModTime = time.Unix(0, 0).UTC()
		hdr.AccessTime = time.Time{}
		hdr.ChangeTime = time.Time{}
		if err := tw.WriteHeader(hdr); err != nil {
			return "", BundleManifest{}, nil, err
		}
		f, openErr := os.Open(path)
		if openErr != nil {
			return "", BundleManifest{}, nil, openErr
		}
		fileHash := sha256.New()
		if _, err := io.Copy(tw, io.TeeReader(f, fileHash)); err != nil {
			f.Close()
			return "", BundleManifest{}, nil, err
		}
		if err := f.Close(); err != nil {
			return "", BundleManifest{}, nil, err
		}
		unpacked += info.Size()
		if unpacked > MaxSkillUnpackedBytes {
			return "", BundleManifest{}, nil, fmt.Errorf("skill %s unpacked size too large: %d bytes > %d", skillName, unpacked, MaxSkillUnpackedBytes)
		}
		if rel == "SKILL.md" {
			skillMDHash = hex.EncodeToString(fileHash.Sum(nil))
		}
	}
	if err := tw.Close(); err != nil {
		return "", BundleManifest{}, nil, err
	}
	if err := gz.Close(); err != nil {
		return "", BundleManifest{}, nil, err
	}
	if err := tmp.Close(); err != nil {
		return "", BundleManifest{}, nil, err
	}
	stat, err := os.Stat(tmp.Name())
	if err != nil {
		return "", BundleManifest{}, nil, err
	}
	if stat.Size() > MaxSkillArchiveBytes {
		return "", BundleManifest{}, nil, fmt.Errorf("skill %s archive too large: %d bytes > %d", skillName, stat.Size(), MaxSkillArchiveBytes)
	}
	manifest = BundleManifest{
		SchemaVersion: 1,
		Name:          skillName,
		Format:        "tar.gz",
		BundlePath:    "bundle.tar.gz",
		BundleSHA256:  hex.EncodeToString(h.Sum(nil)),
		BundleBytes:   stat.Size(),
		UnpackedBytes: unpacked,
		FileCount:     len(files),
		SkillMDSHA256: skillMDHash,
		Source:        source,
		CreatedAt:     time.Now().UTC(),
	}
	return tmp.Name(), manifest, cleanup, nil
}

// PublishSkillBundle stores one runtime skill as an archive plus manifest.
func PublishSkillBundle(ctx context.Context, ws workspace.Store, owner, skillName, rootDir string, source BundleSource) (*BundleManifest, error) {
	if ws != nil && owner == "" {
		return nil, fmt.Errorf("skill bundle owner is required")
	}
	skillDir := filepath.Join(rootDir, skillName)
	archivePath, manifest, cleanup, err := buildSkillArchive(skillDir, skillName, source)
	if err != nil {
		return nil, err
	}
	if cleanup != nil {
		defer cleanup()
	}

	if ws != nil {
		f, err := os.Open(archivePath)
		if err != nil {
			return nil, err
		}
		if err := ws.Put(ctx, owner, "", "", bundleArchiveKey(skillName), f, manifest.BundleBytes, "application/gzip"); err != nil {
			f.Close()
			return nil, fmt.Errorf("put skill bundle %s: %w", skillName, err)
		}
		if err := f.Close(); err != nil {
			return nil, err
		}
		manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
		if err != nil {
			return nil, err
		}
		if err := ws.Put(ctx, owner, "", "", bundleManifestKey(skillName), strings.NewReader(string(manifestBytes)), int64(len(manifestBytes)), "application/json"); err != nil {
			if derr := ws.Delete(ctx, owner, "", "", bundleArchiveKey(skillName)); derr != nil && !errors.Is(derr, workspace.ErrNotFound) {
				slog.Warn("cleanup orphan skill bundle failed", "owner", owner, "skill", skillName, "error", derr)
			}
			return nil, fmt.Errorf("put skill manifest %s: %w", skillName, err)
		}
	}
	if err := writeLocalManifest(skillDir, &manifest); err != nil {
		slog.Warn("write local skill manifest failed", "owner", owner, "skill", skillName, "error", err)
	}
	slog.Info("skill bundle published", "owner", owner, "skill", skillName, "files", manifest.FileCount, "bundle_bytes", manifest.BundleBytes, "unpacked_bytes", manifest.UnpackedBytes)
	return &manifest, nil
}

func readManifest(ctx context.Context, ws workspace.Store, owner, skillName string) (*BundleManifest, error) {
	rc, err := ws.Get(ctx, owner, "", "", bundleManifestKey(skillName))
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	var manifest BundleManifest
	if err := json.NewDecoder(rc).Decode(&manifest); err != nil {
		return nil, err
	}
	return &manifest, nil
}

func writeLocalManifest(skillDir string, manifest *BundleManifest) error {
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(skillDir, localManifestName), data, 0o644)
}

func localManifestMatches(skillDir string, remote *BundleManifest) bool {
	data, err := os.ReadFile(filepath.Join(skillDir, localManifestName))
	if err != nil {
		return false
	}
	var local BundleManifest
	if err := json.Unmarshal(data, &local); err != nil {
		return false
	}
	return local.BundleSHA256 != "" && local.BundleSHA256 == remote.BundleSHA256
}

func copyAndHash(dst string, src io.Reader, h hash.Hash) (int64, error) {
	f, err := os.Create(dst)
	if err != nil {
		return 0, err
	}
	n, copyErr := io.Copy(f, io.TeeReader(src, h))
	closeErr := f.Close()
	if copyErr != nil {
		return n, copyErr
	}
	return n, closeErr
}

func extractSkillArchive(archivePath, targetDir string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	targetAbs, err := filepath.Abs(targetDir)
	if err != nil {
		return err
	}
	fileCount := 0
	var unpacked int64
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		rel, err := validateRelativePath(hdr.Name)
		if err != nil {
			return err
		}
		dest := filepath.Join(targetAbs, rel)
		destAbs, err := filepath.Abs(dest)
		if err != nil {
			return err
		}
		if destAbs != targetAbs && !strings.HasPrefix(destAbs, targetAbs+string(os.PathSeparator)) {
			return fmt.Errorf("archive path escapes target: %s", hdr.Name)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(destAbs, 0o755); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			if hdr.Size > MaxSkillFileBytes {
				return fmt.Errorf("archive entry %s too large: %d bytes > %d", hdr.Name, hdr.Size, MaxSkillFileBytes)
			}
			if rel == "SKILL.md" && hdr.Size > MaxSkillMDBytes {
				return fmt.Errorf("archive SKILL.md too large: %d bytes > %d", hdr.Size, MaxSkillMDBytes)
			}
			if err := os.MkdirAll(filepath.Dir(destAbs), 0o755); err != nil {
				return err
			}
			out, err := os.OpenFile(destAbs, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, os.FileMode(hdr.Mode).Perm())
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, tr); err != nil {
				out.Close()
				return err
			}
			if err := out.Close(); err != nil {
				return err
			}
			fileCount++
			unpacked += hdr.Size
			if fileCount > MaxSkillFileCount {
				return fmt.Errorf("archive has too many files: %d > %d", fileCount, MaxSkillFileCount)
			}
			if unpacked > MaxSkillUnpackedBytes {
				return fmt.Errorf("archive unpacked size too large: %d bytes > %d", unpacked, MaxSkillUnpackedBytes)
			}
		default:
			return fmt.Errorf("unsupported archive entry %s", hdr.Name)
		}
	}
	if _, err := os.Stat(filepath.Join(targetDir, "SKILL.md")); err != nil {
		return fmt.Errorf("extracted skill missing SKILL.md: %w", err)
	}
	return nil
}

// HydrateSkillBundles mirrors published bundle archives into local skill dirs.
func HydrateSkillBundles(ctx context.Context, ws workspace.Store, owner, rootDir string, keepLocal ...string) error {
	if ws == nil {
		return nil
	}
	if err := os.MkdirAll(rootDir, 0o755); err != nil {
		return fmt.Errorf("create skill root %s: %w", rootDir, err)
	}
	objs, err := ws.List(ctx, owner, "", "")
	if err != nil {
		return fmt.Errorf("list workspace skill bundles for %s: %w", owner, err)
	}
	remoteSkills := make(map[string]bool)
	hydrated := 0
	for _, o := range objs {
		p := filepath.ToSlash(o.Path)
		if !strings.HasPrefix(p, skillBundlesKeyPrefix+"/") || !strings.HasSuffix(p, "/manifest.json") {
			continue
		}
		rest := strings.TrimPrefix(p, skillBundlesKeyPrefix+"/")
		skillName := strings.TrimSuffix(rest, "/manifest.json")
		if skillName == "" || strings.Contains(skillName, "/") {
			continue
		}
		remoteSkills[skillName] = true
		manifest, err := readManifest(ctx, ws, owner, skillName)
		if err != nil {
			logx.Warn(ctx, "skill manifest read failed", "owner", owner, "skill", skillName, "error", err)
			continue
		}
		target := filepath.Join(rootDir, skillName)
		if localManifestMatches(target, manifest) {
			logx.Debug(ctx, "skill bundle hydrate skipped", "owner", owner, "skill", skillName)
			continue
		}
		rc, err := ws.Get(ctx, owner, "", "", bundleArchiveKey(skillName))
		if err != nil {
			logx.Warn(ctx, "skill bundle download failed", "owner", owner, "skill", skillName, "error", err)
			continue
		}
		tmpArchive, err := os.CreateTemp("", "fastclaw-skill-hydrate-*.tar.gz")
		if err != nil {
			rc.Close()
			return err
		}
		tmpArchivePath := tmpArchive.Name()
		tmpArchive.Close()
		h := sha256.New()
		if _, err := copyAndHash(tmpArchivePath, rc, h); err != nil {
			rc.Close()
			_ = os.Remove(tmpArchivePath)
			return fmt.Errorf("copy skill bundle %s: %w", skillName, err)
		}
		rc.Close()
		if got := hex.EncodeToString(h.Sum(nil)); got != manifest.BundleSHA256 {
			_ = os.Remove(tmpArchivePath)
			logx.Error(ctx, "skill bundle hash mismatch", "owner", owner, "skill", skillName, "want", manifest.BundleSHA256, "got", got)
			continue
		}
		tmpDir, err := os.MkdirTemp(rootDir, ".fastclaw-skill-*")
		if err != nil {
			_ = os.Remove(tmpArchivePath)
			return err
		}
		if err := extractSkillArchive(tmpArchivePath, tmpDir); err != nil {
			_ = os.Remove(tmpArchivePath)
			_ = os.RemoveAll(tmpDir)
			return fmt.Errorf("extract skill bundle %s: %w", skillName, err)
		}
		_ = os.Remove(tmpArchivePath)
		if err := writeLocalManifest(tmpDir, manifest); err != nil {
			_ = os.RemoveAll(tmpDir)
			return err
		}
		if err := os.RemoveAll(target); err != nil {
			_ = os.RemoveAll(tmpDir)
			return err
		}
		if err := os.Rename(tmpDir, target); err != nil {
			_ = os.RemoveAll(tmpDir)
			return err
		}
		hydrated++
	}

	keep := make(map[string]bool, len(keepLocal))
	for _, name := range keepLocal {
		keep[name] = true
	}
	removed := 0
	if entries, err := os.ReadDir(rootDir); err == nil && len(remoteSkills) > 0 {
		for _, e := range entries {
			if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			if remoteSkills[e.Name()] || keep[e.Name()] {
				continue
			}
			if err := os.RemoveAll(filepath.Join(rootDir, e.Name())); err != nil {
				logx.Warn(ctx, "failed to prune stale local skill", "owner", owner, "skill", e.Name(), "error", err)
				continue
			}
			removed++
		}
	}
	if hydrated > 0 || removed > 0 {
		logx.Info(ctx, "skill bundles hydrated", "owner", owner, "dir", rootDir, "hydrated", hydrated, "pruned", removed)
	}
	return nil
}

// DeleteSkillBundle removes the published archive and manifest for a skill.
func DeleteSkillBundle(ctx context.Context, ws workspace.Store, owner, skillName string) error {
	if ws == nil {
		return nil
	}
	for _, key := range []string{bundleManifestKey(skillName), bundleArchiveKey(skillName)} {
		if err := ws.Delete(ctx, owner, "", "", key); err != nil && !errors.Is(err, workspace.ErrNotFound) {
			return fmt.Errorf("delete %s: %w", key, err)
		}
	}
	slog.Info("skill bundle deleted", "owner", owner, "skill", skillName)
	return nil
}

// DeleteSkill removes all remote state for a runtime skill, including the
// published bundle and any active draft files.
func DeleteSkill(ctx context.Context, ws workspace.Store, owner, skillName string) error {
	if ws == nil {
		return nil
	}
	// workspace.Store currently exposes only full-scope List. If a prefix-list
	// API is added later, use it here with draftFilesPrefix(skillName).
	objs, err := ws.List(ctx, owner, "", "")
	if err != nil {
		return fmt.Errorf("list skill drafts %s: %w", skillName, err)
	}
	keys := []string{bundleManifestKey(skillName), bundleArchiveKey(skillName)}
	for _, o := range objs {
		p := filepath.ToSlash(o.Path)
		if p != draftManifestKey(skillName) && !strings.HasPrefix(p, draftFilesPrefix(skillName)) {
			continue
		}
		keys = append(keys, p)
	}
	for _, key := range keys {
		if err := ws.Delete(ctx, owner, "", "", key); err != nil && !errors.Is(err, workspace.ErrNotFound) {
			return fmt.Errorf("delete %s: %w", key, err)
		}
	}
	slog.Info("skill deleted", "owner", owner, "skill", skillName)
	return nil
}

// ListRemoteSkillBundles returns skill names that have a published manifest.
func ListRemoteSkillBundles(ctx context.Context, ws workspace.Store, owner string) ([]string, error) {
	if ws == nil {
		return nil, nil
	}
	objs, err := ws.List(ctx, owner, "", "")
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool)
	for _, o := range objs {
		p := filepath.ToSlash(o.Path)
		if !strings.HasPrefix(p, skillBundlesKeyPrefix+"/") || !strings.HasSuffix(p, "/manifest.json") {
			continue
		}
		rest := strings.TrimPrefix(p, skillBundlesKeyPrefix+"/")
		name := strings.TrimSuffix(rest, "/manifest.json")
		if name != "" && !strings.Contains(name, "/") {
			seen[name] = true
		}
	}
	out := make([]string, 0, len(seen))
	for name := range seen {
		out = append(out, name)
	}
	sort.Strings(out)
	return out, nil
}

func putDraftManifest(ctx context.Context, ws workspace.Store, owner, skillName string) error {
	if ws == nil || owner == "" {
		return nil
	}
	now := time.Now().UTC()
	meta := draftManifest{SchemaVersion: 1, Name: skillName, Generation: now.UnixNano(), CreatedAt: now, UpdatedAt: now}
	data, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	return ws.Put(ctx, owner, "", "", draftManifestKey(skillName), strings.NewReader(string(data)), int64(len(data)), "application/json")
}

func persistDraftFiles(ctx context.Context, ws workspace.Store, owner, skillName, draftDir string) error {
	if ws == nil || owner == "" {
		return nil
	}
	return filepath.Walk(draftDir, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if info.IsDir() {
			return nil
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil
		}
		rel, err := filepath.Rel(draftDir, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == localManifestName {
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		if err := ws.Put(ctx, owner, "", "", draftFileKey(skillName, rel), f, info.Size(), ""); err != nil {
			f.Close()
			return err
		}
		return f.Close()
	})
}

func hydrateDraftFromStore(ctx context.Context, ws workspace.Store, owner, skillName, rootDir string) (bool, error) {
	if ws == nil || owner == "" {
		return false, nil
	}
	objs, err := ws.List(ctx, owner, "", "")
	if err != nil {
		return false, err
	}
	prefix := draftFilesPrefix(skillName)
	found := false
	dstRoot := draftFilesDir(rootDir, skillName)
	for _, o := range objs {
		p := filepath.ToSlash(o.Path)
		if !strings.HasPrefix(p, prefix) {
			continue
		}
		rel, err := validateRelativePath(strings.TrimPrefix(p, prefix))
		if err != nil {
			continue
		}
		rc, err := ws.Get(ctx, owner, "", "", p)
		if err != nil {
			return false, err
		}
		dst := filepath.Join(dstRoot, rel)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			rc.Close()
			return false, err
		}
		out, err := os.Create(dst)
		if err != nil {
			rc.Close()
			return false, err
		}
		if _, err := io.Copy(out, rc); err != nil {
			out.Close()
			rc.Close()
			return false, err
		}
		out.Close()
		rc.Close()
		found = true
	}
	return found, nil
}

// EnsureSkillDraft returns a local editable draft directory for one skill.
func EnsureSkillDraft(ctx context.Context, ws workspace.Store, owner, skillName, rootDir string) (string, error) {
	draftDir := draftFilesDir(rootDir, skillName)
	if _, err := os.Stat(draftDir); err == nil {
		return draftDir, nil
	}
	if ok, err := hydrateDraftFromStore(ctx, ws, owner, skillName, rootDir); err != nil {
		return "", err
	} else if ok {
		return draftDir, nil
	}
	publishedDir := filepath.Join(rootDir, skillName)
	if _, err := os.Stat(publishedDir); err == nil {
		if err := copyDir(publishedDir, draftDir); err != nil {
			return "", err
		}
	} else if err := os.MkdirAll(draftDir, 0o755); err != nil {
		return "", err
	}
	if err := persistDraftFiles(ctx, ws, owner, skillName, draftDir); err != nil {
		return "", err
	}
	if err := putDraftManifest(ctx, ws, owner, skillName); err != nil {
		return "", err
	}
	slog.Info("skill draft created", "owner", owner, "skill", skillName)
	return draftDir, nil
}

// WriteSkillDraftFile writes one file to the active draft and persists it.
func WriteSkillDraftFile(ctx context.Context, ws workspace.Store, owner, skillName, rootDir, relPath string, data []byte) (string, error) {
	rel, err := validateRelativePath(relPath)
	if err != nil {
		return "", err
	}
	draftDir, err := EnsureSkillDraft(ctx, ws, owner, skillName, rootDir)
	if err != nil {
		return "", err
	}
	target := filepath.Join(draftDir, rel)
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(target, data, 0o644); err != nil {
		return "", err
	}
	if ws != nil && owner != "" {
		if err := ws.Put(ctx, owner, "", "", draftFileKey(skillName, rel), strings.NewReader(string(data)), int64(len(data)), ""); err != nil {
			return "", err
		}
		if err := putDraftManifest(ctx, ws, owner, skillName); err != nil {
			return "", err
		}
	}
	slog.Info("skill draft file written", "owner", owner, "skill", skillName, "path", filepath.ToSlash(rel), "bytes", len(data))
	return target, nil
}

// ReadSkillDraftOrPublishedFile reads draft content when present, otherwise published local content.
func ReadSkillDraftOrPublishedFile(ctx context.Context, ws workspace.Store, owner, skillName, rootDir, relPath string) ([]byte, string, error) {
	rel, err := validateRelativePath(relPath)
	if err != nil {
		return nil, "", err
	}
	draftPath := filepath.Join(draftFilesDir(rootDir, skillName), rel)
	if data, err := os.ReadFile(draftPath); err == nil {
		return data, draftPath, nil
	}
	if _, statErr := os.Stat(filepath.Dir(draftPath)); os.IsNotExist(statErr) {
		if ok, err := hydrateDraftFromStore(ctx, ws, owner, skillName, rootDir); err != nil {
			return nil, "", err
		} else if ok {
			data, err := os.ReadFile(draftPath)
			return data, draftPath, err
		}
	}
	publishedPath := filepath.Join(rootDir, skillName, rel)
	data, err := os.ReadFile(publishedPath)
	return data, publishedPath, err
}

// PublishSkillDraft validates and publishes the active draft as a runtime bundle.
func PublishSkillDraft(ctx context.Context, ws workspace.Store, owner, skillName, rootDir string, source BundleSource) (*BundleManifest, error) {
	draftDir, err := EnsureSkillDraft(ctx, ws, owner, skillName, rootDir)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(filepath.Join(draftDir, "SKILL.md")); err != nil {
		return nil, fmt.Errorf("draft skill %s missing SKILL.md: %w", skillName, err)
	}
	publishedDir := filepath.Join(rootDir, skillName)
	if err := copyDir(draftDir, publishedDir); err != nil {
		return nil, err
	}
	manifest, err := PublishSkillBundle(ctx, ws, owner, skillName, rootDir, source)
	if err != nil {
		return nil, err
	}
	_ = os.RemoveAll(filepath.Join(draftRootForSkillsDir(rootDir), skillName))
	if ws != nil && owner != "" {
		objs, err := ws.List(ctx, owner, "", "")
		if err == nil {
			for _, o := range objs {
				p := filepath.ToSlash(o.Path)
				if p == draftManifestKey(skillName) || strings.HasPrefix(p, draftFilesPrefix(skillName)) {
					if err := ws.Delete(ctx, owner, "", "", p); err != nil && !errors.Is(err, workspace.ErrNotFound) {
						slog.Warn("delete skill draft object failed", "owner", owner, "skill", skillName, "path", p, "error", err)
					}
				}
			}
		}
	}
	slog.Info("skill draft published", "owner", owner, "skill", skillName)
	return manifest, nil
}
