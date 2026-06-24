package workspace

import (
	"context"
	"crypto/sha256"
	"encoding/base32"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const directFSLockTTL = 5 * time.Minute

func (s *DirectFSStore) lockScopes(ctx context.Context, scopes ...string) (func(), error) {
	keys := make([]string, 0, len(scopes))
	seen := make(map[string]struct{}, len(scopes))
	for _, scope := range scopes {
		key := directFSLockKey(scope)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		keys = append(keys, key)
	}
	sort.Strings(keys)
	acquired := make([]string, 0, len(keys))
	for _, key := range keys {
		lockPath := filepath.Join(s.root, directFSLocksDir, key+".lock")
		if err := acquireDirectFSLock(ctx, lockPath); err != nil {
			for i := len(acquired) - 1; i >= 0; i-- {
				_ = os.RemoveAll(acquired[i])
			}
			return nil, err
		}
		acquired = append(acquired, lockPath)
	}
	return func() {
		for i := len(acquired) - 1; i >= 0; i-- {
			_ = os.RemoveAll(acquired[i])
		}
	}, nil
}

func acquireDirectFSLock(ctx context.Context, lockPath string) error {
	for {
		err := os.Mkdir(lockPath, 0o755)
		if err == nil {
			_ = os.WriteFile(filepath.Join(lockPath, "owner"), []byte(os.Getenv("HOSTNAME")+"\n"), 0o644)
			_ = os.WriteFile(filepath.Join(lockPath, "created_at"), []byte(time.Now().UTC().Format(time.RFC3339Nano)+"\n"), 0o644)
			return nil
		}
		if !os.IsExist(err) {
			return err
		}
		if info, statErr := os.Stat(lockPath); statErr == nil && time.Since(info.ModTime()) > directFSLockTTL {
			_ = os.RemoveAll(lockPath)
			continue
		} else if statErr != nil && os.IsNotExist(statErr) {
			continue
		} else if statErr != nil {
			return statErr
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(25 * time.Millisecond):
		}
	}
}

func directFSLockKey(scope string) string {
	sum := sha256.Sum256([]byte(filepath.Clean(scope)))
	return strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(sum[:]))
}
