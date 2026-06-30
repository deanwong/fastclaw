package workspace

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/logx"
	"github.com/fastclaw-ai/fastclaw/internal/store"
)

type DirectFSUsageScanner struct {
	st     store.WorkspaceFSUsageStore
	scoper SessionScoper
}

type DirectFSUsageScannerOptions struct {
	Store  store.WorkspaceFSUsageStore
	Scoper SessionScoper
}

type DirectFSUsageScanOptions struct {
	StaleBefore time.Time
	Limit       int
}

type DirectFSUsageScanResult struct {
	Scanned       int
	Failed        int
	TotalHotBytes int64
}

func NewDirectFSUsageScanner(opts DirectFSUsageScannerOptions) (*DirectFSUsageScanner, error) {
	if opts.Store == nil {
		return nil, errors.New("workspace usage scanner requires store")
	}
	if opts.Scoper == nil {
		return nil, errors.New("workspace usage scanner requires DirectFS scoper")
	}
	return &DirectFSUsageScanner{st: opts.Store, scoper: opts.Scoper}, nil
}

func (s *DirectFSUsageScanner) ScanBatch(ctx context.Context, opts DirectFSUsageScanOptions) (DirectFSUsageScanResult, error) {
	if opts.Limit <= 0 {
		opts.Limit = 100
	}
	if opts.StaleBefore.IsZero() {
		opts.StaleBefore = time.Now().UTC().Add(-30 * time.Minute)
	}
	candidates, err := s.st.ListWorkspaceFSUsageCandidates(ctx, opts.StaleBefore, opts.Limit)
	if err != nil {
		return DirectFSUsageScanResult{}, err
	}
	result := DirectFSUsageScanResult{}
	for _, c := range candidates {
		select {
		case <-ctx.Done():
			return result, ctx.Err()
		default:
		}
		rec := s.scanSession(c)
		logx.Info(ctx, "directfs usage scanned",
			"user_id", rec.UserID,
			"agent_id", rec.AgentID,
			"session_id", rec.SessionID,
			"project_id", rec.ProjectID,
			"state", rec.State,
			"hot_bytes", rec.HotSizeBytes,
			"files", rec.FileCount,
			"dirs", rec.DirCount,
			"error", rec.ErrorMessage,
		)
		if err := s.st.UpsertWorkspaceFSSessionUsage(ctx, &rec); err != nil {
			return result, err
		}
		result.Scanned++
		result.TotalHotBytes += rec.HotSizeBytes
		if rec.State == store.WorkspaceFSUsageScanFailed {
			result.Failed++
		}
	}
	return result, nil
}

func (s *DirectFSUsageScanner) scanSession(c store.WorkspaceFSSessionCandidate) store.WorkspaceFSSessionUsage {
	now := time.Now().UTC()
	rec := store.WorkspaceFSSessionUsage{
		UserID:     c.UserID,
		AgentID:    c.AgentID,
		SessionID:  c.SessionID,
		ProjectID:  c.ProjectID,
		State:      store.WorkspaceFSUsageHot,
		ScannedAt:  now,
		LastSeenAt: c.LastActiveAt,
		UpdatedAt:  now,
	}
	dir, ok := s.scoper.SessionScopeDir(c.AgentID, c.ProjectID, c.SessionID)
	if !ok {
		rec.State = store.WorkspaceFSUsageScanFailed
		rec.ErrorMessage = "session scope unavailable"
		return rec
	}
	summary, err := scanDirectFSUsageDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			rec.State = store.WorkspaceFSUsageNotPresent
			return rec
		}
		rec.State = store.WorkspaceFSUsageScanFailed
		rec.ErrorMessage = err.Error()
		return rec
	}
	rec.HotSizeBytes = summary.hotBytes
	rec.FileCount = summary.files
	rec.DirCount = summary.dirs
	return rec
}

func ScanSessionUsage(ctx context.Context, scoper SessionScoper, st store.WorkspaceFSUsageStore, c store.WorkspaceFSSessionCandidate) (store.WorkspaceFSSessionUsage, error) {
	if scoper == nil {
		return store.WorkspaceFSSessionUsage{}, errors.New("workspace usage scan requires scoper")
	}
	if st == nil {
		return store.WorkspaceFSSessionUsage{}, errors.New("workspace usage scan requires store")
	}
	scanner := &DirectFSUsageScanner{st: st, scoper: scoper}
	rec := scanner.scanSession(c)
	logx.Info(ctx, "directfs usage scanned",
		"user_id", rec.UserID,
		"agent_id", rec.AgentID,
		"session_id", rec.SessionID,
		"project_id", rec.ProjectID,
		"state", rec.State,
		"hot_bytes", rec.HotSizeBytes,
		"files", rec.FileCount,
		"dirs", rec.DirCount,
		"error", rec.ErrorMessage,
	)
	if err := st.UpsertWorkspaceFSSessionUsage(ctx, &rec); err != nil {
		return rec, err
	}
	return rec, nil
}

type directFSUsageSummary struct {
	hotBytes int64
	files    int64
	dirs     int64
}

func scanDirectFSUsageDir(root string) (directFSUsageSummary, error) {
	cleanRoot, err := filepath.Abs(root)
	if err != nil {
		return directFSUsageSummary{}, err
	}
	rootInfo, err := os.Lstat(cleanRoot)
	if err != nil {
		return directFSUsageSummary{}, err
	}
	if !rootInfo.IsDir() {
		return directFSUsageSummary{}, fmt.Errorf("workspace usage scope is not a directory")
	}
	var out directFSUsageSummary
	err = filepath.WalkDir(cleanRoot, func(p string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if errors.Is(walkErr, os.ErrNotExist) {
				return filepath.SkipDir
			}
			return walkErr
		}
		rel, err := filepath.Rel(cleanRoot, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if entry.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if entry.IsDir() {
			if rel != "." && (directFSIsInternalPath(rel) || IsRuntimeOnlyPath(rel)) {
				return filepath.SkipDir
			}
			if rel != "." {
				out.dirs++
			}
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || directFSIsInternalPath(rel) || IsRuntimeOnlyPath(rel) {
			return nil
		}
		out.hotBytes += info.Size()
		out.files++
		return nil
	})
	if err != nil {
		logx.Debug(context.Background(), "directfs usage scan failed", "root", cleanRoot, "error", err)
	}
	return out, err
}
