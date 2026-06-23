package workspace

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/store"
)

func TestWorkspacePersistencePolicy(t *testing.T) {
	tests := []struct {
		path      string
		runtime   bool
		persisted bool
	}{
		{path: "node_modules/pkg/index.js", runtime: true, persisted: false},
		{path: "nested/node_modules/pkg/index.js", runtime: true, persisted: false},
		{path: ".venv/bin/python", runtime: true, persisted: false},
		{path: "venv/lib/python/site-packages/pkg.py", runtime: true, persisted: false},
		{path: ".next/cache/file", runtime: true, persisted: false},
		{path: ".yarn/cache/pkg.zip", runtime: true, persisted: false},
		{path: `nested\.venv\bin\python`, runtime: true, persisted: false},
		{path: ".fastclaw-materialized-ready", runtime: false, persisted: false},
		{path: ".session-marker", runtime: false, persisted: false},
		{path: "src/index.ts", runtime: false, persisted: true},
		{path: "dist/app.js", runtime: false, persisted: true},
		{path: "build/output.js", runtime: false, persisted: true},
		{path: ".yarn/releases/yarn.cjs", runtime: false, persisted: true},
	}

	for _, tt := range tests {
		if got := IsRuntimeOnlyPath(tt.path); got != tt.runtime {
			t.Fatalf("IsRuntimeOnlyPath(%q) = %v, want %v", tt.path, got, tt.runtime)
		}
		if got := ShouldPersistPathToCatalog(tt.path); got != tt.persisted {
			t.Fatalf("ShouldPersistPathToCatalog(%q) = %v, want %v", tt.path, got, tt.persisted)
		}
	}
}

func TestLoadPersistencePolicyFromConfig(t *testing.T) {
	ctx := context.Background()
	st := newPolicyTestStore(t, ctx)
	if err := st.SaveConfig(ctx, &store.ConfigRecord{
		Kind:    store.KindSetting,
		Name:    PersistenceSettingName,
		Enabled: true,
		Data: map[string]interface{}{
			"derivedArtifacts": []interface{}{"vendor/cache/", "tmp/*.sock"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	policy, err := LoadPersistencePolicy(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	if !policy.IsRuntimeOnlyPath("project/vendor/cache/pkg.tar") {
		t.Fatalf("configured derived artifact directory did not match")
	}
	if !policy.IsRuntimeOnlyPath("tmp/socket.sock") {
		t.Fatalf("configured derived artifact glob did not match")
	}
	if !policy.IsRuntimeOnlyPath("node_modules/pkg/index.js") {
		t.Fatalf("default derived artifact should still match")
	}
}

func TestLoadPersistencePolicyCanReplaceDefaults(t *testing.T) {
	ctx := context.Background()
	st := newPolicyTestStore(t, ctx)
	if err := st.SaveConfig(ctx, &store.ConfigRecord{
		Kind:    store.KindSetting,
		Name:    PersistenceSettingName,
		Enabled: true,
		Data: map[string]interface{}{
			"includeDefaults":  false,
			"derivedArtifacts": []interface{}{"custom-cache/"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	policy, err := LoadPersistencePolicy(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	if policy.IsRuntimeOnlyPath("node_modules/pkg/index.js") {
		t.Fatalf("default derived artifact should not match when includeDefaults=false")
	}
	if !policy.IsRuntimeOnlyPath(filepath.ToSlash(filepath.Join("nested", "custom-cache", "file"))) {
		t.Fatalf("custom derived artifact should match")
	}
}

func TestEnsurePersistencePolicyConfigCreatesDefaultRow(t *testing.T) {
	ctx := context.Background()
	st := newPolicyTestStore(t, ctx)
	if err := EnsurePersistencePolicyConfig(ctx, st); err != nil {
		t.Fatal(err)
	}
	rec, err := st.GetConfigByName(ctx, store.KindSetting, "", "", PersistenceSettingName)
	if err != nil {
		t.Fatal(err)
	}
	if rec == nil || !rec.Enabled {
		t.Fatalf("expected enabled workspace persistence config, got %#v", rec)
	}
	if includeDefaults, ok := rec.Data["includeDefaults"].(bool); !ok || includeDefaults {
		t.Fatalf("seeded config should define full list with includeDefaults=false, got %#v", rec.Data["includeDefaults"])
	}
	if patterns := stringSliceSetting(rec.Data, "derivedArtifacts"); len(patterns) == 0 {
		t.Fatalf("seeded config missing derivedArtifacts: %#v", rec.Data)
	}
}

func TestEnsurePersistencePolicyConfigDoesNotOverwriteExistingRow(t *testing.T) {
	ctx := context.Background()
	st := newPolicyTestStore(t, ctx)
	if err := st.SaveConfig(ctx, &store.ConfigRecord{
		Kind:    store.KindSetting,
		Name:    PersistenceSettingName,
		Enabled: true,
		Data: map[string]interface{}{
			"includeDefaults":  false,
			"derivedArtifacts": []interface{}{"custom-cache/"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := EnsurePersistencePolicyConfig(ctx, st); err != nil {
		t.Fatal(err)
	}
	policy, err := LoadPersistencePolicy(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	if policy.IsRuntimeOnlyPath("node_modules/pkg/index.js") {
		t.Fatalf("existing config was overwritten with defaults")
	}
	if !policy.IsRuntimeOnlyPath("custom-cache/file") {
		t.Fatalf("existing custom config was not preserved")
	}
}

func newPolicyTestStore(t *testing.T, ctx context.Context) *store.DBStore {
	t.Helper()
	root := t.TempDir()
	st, err := store.NewDBStore("sqlite", "file:"+filepath.Join(root, "policy.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	return st
}
