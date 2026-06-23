package workspace

import (
	"context"
	"errors"
	"path"
	"strings"
	"sync/atomic"

	"github.com/fastclaw-ai/fastclaw/internal/store"
)

const PersistenceSettingName = "workspace.persistence"

var defaultDerivedArtifactPatterns = []string{
	".cache/",
	// ".git/",
	".mypy_cache/",
	".next/",
	".npm/",
	".parcel-cache/",
	".pnpm-store/",
	".pytest_cache/",
	".ruff_cache/",
	".turbo/",
	".venv/",
	".vite/",
	"__pycache__/",
	"node_modules/",
	"venv/",
	".yarn/cache/",
}

var activePersistencePolicy atomic.Value // stores *PersistencePolicy

type PersistencePolicy struct {
	derivedArtifacts []string
}

func DefaultPersistencePolicy() *PersistencePolicy {
	return NewPersistencePolicy(defaultDerivedArtifactPatterns)
}

func NewPersistencePolicy(patterns []string) *PersistencePolicy {
	out := make([]string, 0, len(patterns))
	seen := make(map[string]struct{}, len(patterns))
	for _, pattern := range patterns {
		pattern = cleanDerivedArtifactPattern(pattern)
		if pattern == "" {
			continue
		}
		if _, ok := seen[pattern]; ok {
			continue
		}
		seen[pattern] = struct{}{}
		out = append(out, pattern)
	}
	return &PersistencePolicy{derivedArtifacts: out}
}

func LoadPersistencePolicy(ctx context.Context, st store.Store) (*PersistencePolicy, error) {
	patterns := append([]string(nil), defaultDerivedArtifactPatterns...)
	if st == nil {
		return NewPersistencePolicy(patterns), nil
	}
	rec, err := st.GetConfigByName(ctx, store.KindSetting, "", "", PersistenceSettingName)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return NewPersistencePolicy(patterns), nil
		}
		return nil, err
	}
	if rec == nil || !rec.Enabled {
		return NewPersistencePolicy(patterns), nil
	}
	if includeDefaults, ok := boolSetting(rec.Data, "includeDefaults"); ok && !includeDefaults {
		patterns = nil
	}
	patterns = append(patterns, stringSliceSetting(rec.Data, "derivedArtifacts")...)
	patterns = append(patterns, stringSliceSetting(rec.Data, "derived_artifacts")...)
	return NewPersistencePolicy(patterns), nil
}

func EnsurePersistencePolicyConfig(ctx context.Context, st store.Store) error {
	if st == nil {
		return nil
	}
	if _, err := st.GetConfigByName(ctx, store.KindSetting, "", "", PersistenceSettingName); err == nil {
		return nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return err
	}
	return st.SaveConfig(ctx, &store.ConfigRecord{
		Kind:    store.KindSetting,
		Name:    PersistenceSettingName,
		Enabled: true,
		Data: map[string]interface{}{
			"includeDefaults":  false,
			"derivedArtifacts": append([]string(nil), defaultDerivedArtifactPatterns...),
		},
	})
}

func ConfigurePersistencePolicy(ctx context.Context, st store.Store) error {
	if err := EnsurePersistencePolicyConfig(ctx, st); err != nil {
		return err
	}
	policy, err := LoadPersistencePolicy(ctx, st)
	if err != nil {
		return err
	}
	activePersistencePolicy.Store(policy)
	return nil
}

// IsRuntimeOnlyPath reports whether a workspace path belongs to dependency or
// cache state. Runtime-only paths may remain on sandbox-local disk, but should
// not be mirrored into the durable catalog.
func IsRuntimeOnlyPath(p string) bool {
	return currentPersistencePolicy().IsRuntimeOnlyPath(p)
}

func (p *PersistencePolicy) IsRuntimeOnlyPath(path string) bool {
	clean := cleanWorkspacePath(path)
	if clean == "" || clean == "." {
		return false
	}
	for _, pattern := range p.derivedArtifacts {
		if matchesDerivedArtifactPattern(pattern, clean) {
			return true
		}
	}
	return false
}

// ShouldPersistPathToCatalog reports whether a workspace path is user-visible
// durable content. Internal materializer files and runtime-only dependency
// state are intentionally excluded.
func ShouldPersistPathToCatalog(p string) bool {
	return !IsMaterializedInternalFile(p) && !IsRuntimeOnlyPath(p)
}

func currentPersistencePolicy() *PersistencePolicy {
	if v := activePersistencePolicy.Load(); v != nil {
		if policy, ok := v.(*PersistencePolicy); ok && policy != nil {
			return policy
		}
	}
	return DefaultPersistencePolicy()
}

func cleanWorkspacePath(p string) string {
	clean := strings.TrimPrefix(path.Clean(strings.ReplaceAll(p, "\\", "/")), "./")
	return strings.TrimPrefix(clean, "/")
}

func cleanDerivedArtifactPattern(pattern string) string {
	pattern = strings.TrimSpace(strings.ReplaceAll(pattern, "\\", "/"))
	if pattern == "" || strings.HasPrefix(pattern, "#") {
		return ""
	}
	dirOnly := strings.HasSuffix(pattern, "/")
	pattern = strings.TrimPrefix(path.Clean("/"+pattern), "/")
	if pattern == "." {
		return ""
	}
	if dirOnly && !strings.HasSuffix(pattern, "/") {
		pattern += "/"
	}
	return pattern
}

func matchesDerivedArtifactPattern(pattern, cleanPath string) bool {
	dirOnly := strings.HasSuffix(pattern, "/")
	pattern = strings.TrimSuffix(pattern, "/")
	if pattern == "" {
		return false
	}
	if !strings.Contains(pattern, "/") {
		for _, part := range strings.Split(cleanPath, "/") {
			if matchPathSegment(pattern, part) {
				return true
			}
		}
		return false
	}
	if dirOnly {
		return cleanPath == pattern || strings.HasPrefix(cleanPath, pattern+"/") || containsPathDir(cleanPath, pattern)
	}
	if ok, _ := path.Match(pattern, cleanPath); ok {
		return true
	}
	return cleanPath == pattern
}

func containsPathDir(cleanPath, dirPattern string) bool {
	parts := strings.Split(cleanPath, "/")
	patternParts := strings.Split(dirPattern, "/")
	if len(patternParts) > len(parts) {
		return false
	}
	for i := 0; i <= len(parts)-len(patternParts); i++ {
		matched := true
		for j, patternPart := range patternParts {
			if !matchPathSegment(patternPart, parts[i+j]) {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
}

func matchPathSegment(pattern, segment string) bool {
	if ok, err := path.Match(pattern, segment); err == nil && ok {
		return true
	}
	return pattern == segment
}

func stringSliceSetting(data map[string]interface{}, key string) []string {
	raw, ok := data[key]
	if !ok || raw == nil {
		return nil
	}
	switch v := raw.(type) {
	case []string:
		return v
	case []interface{}:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	case string:
		lines := strings.FieldsFunc(v, func(r rune) bool {
			return r == '\n' || r == ','
		})
		out := make([]string, 0, len(lines))
		for _, line := range lines {
			out = append(out, line)
		}
		return out
	default:
		return nil
	}
}

func boolSetting(data map[string]interface{}, key string) (bool, bool) {
	raw, ok := data[key]
	if !ok {
		return false, false
	}
	v, ok := raw.(bool)
	return v, ok
}
