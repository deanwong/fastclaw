package skills

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
)

type LocalSkillPublishResult struct {
	PublishedDir string
	FileCount    int
}

func PublishSkillDraftLocal(ctx context.Context, skillName, rootDir string) (*LocalSkillPublishResult, error) {
	draftDir, err := EnsureSkillDraft(ctx, nil, "", skillName, rootDir)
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
	count, err := countLocalSkillFiles(publishedDir)
	if err != nil {
		return nil, err
	}
	_ = os.RemoveAll(filepath.Join(draftRootForSkillsDir(rootDir), skillName))
	return &LocalSkillPublishResult{PublishedDir: publishedDir, FileCount: count}, nil
}

func countLocalSkillFiles(root string) (int, error) {
	count := 0
	err := filepath.Walk(root, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return nil
		}
		count++
		return nil
	})
	return count, err
}
