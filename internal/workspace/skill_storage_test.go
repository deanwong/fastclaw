package workspace

import (
	"context"
	"io"
	"path/filepath"
	"testing"
	"time"
)

func TestSkillStorageModeDefaultsToWorkspaceBundles(t *testing.T) {
	var ws Store = skillStorageModeTestStore{}
	if got := SkillStorageModeOf(ws); got != SkillStorageWorkspaceBundles {
		t.Fatalf("SkillStorageModeOf unknown store = %q, want %q", got, SkillStorageWorkspaceBundles)
	}
	if UsesSharedHomeSkills(ws) {
		t.Fatal("UsesSharedHomeSkills unknown store = true, want false")
	}
}

func TestCatalogBackedStoreUsesWorkspaceBundles(t *testing.T) {
	ws := NewCatalogBackedStore(nil, nil)
	if got := ws.SkillStorageMode(); got != SkillStorageWorkspaceBundles {
		t.Fatalf("CatalogBackedStore.SkillStorageMode = %q, want %q", got, SkillStorageWorkspaceBundles)
	}
}

func TestDirectFSStoreUsesSharedHomeSkills(t *testing.T) {
	ws, err := NewDirectFSStore(filepath.Join(t.TempDir(), "directfs"))
	if err != nil {
		t.Fatalf("NewDirectFSStore: %v", err)
	}
	if got := ws.SkillStorageMode(); got != SkillStorageSharedHome {
		t.Fatalf("DirectFSStore.SkillStorageMode = %q, want %q", got, SkillStorageSharedHome)
	}
	if !UsesSharedHomeSkills(ws) {
		t.Fatal("UsesSharedHomeSkills DirectFSStore = false, want true")
	}
}

type skillStorageModeTestStore struct{}

func (skillStorageModeTestStore) Put(context.Context, string, string, string, string, io.Reader, int64, string) error {
	return nil
}

func (skillStorageModeTestStore) Get(context.Context, string, string, string, string) (io.ReadCloser, error) {
	return nil, ErrNotFound
}

func (skillStorageModeTestStore) Stat(context.Context, string, string, string, string) (*ObjectInfo, error) {
	return nil, ErrNotFound
}

func (skillStorageModeTestStore) List(context.Context, string, string, string) ([]ObjectInfo, error) {
	return nil, nil
}

func (skillStorageModeTestStore) Delete(context.Context, string, string, string, string) error {
	return nil
}

func (skillStorageModeTestStore) Move(context.Context, string, string, string, string, string) error {
	return nil
}

func (skillStorageModeTestStore) SignedURL(context.Context, string, string, string, string, time.Duration) (string, error) {
	return "", ErrSignedURLUnsupported
}
