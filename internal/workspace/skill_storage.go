package workspace

type SkillStorageMode string

const (
	SkillStorageWorkspaceBundles SkillStorageMode = "workspace_bundles"
	SkillStorageSharedHome       SkillStorageMode = "shared_home"
)

type SkillStorageModeProvider interface {
	SkillStorageMode() SkillStorageMode
}

func SkillStorageModeOf(ws Store) SkillStorageMode {
	if provider, ok := ws.(SkillStorageModeProvider); ok {
		return provider.SkillStorageMode()
	}
	return SkillStorageWorkspaceBundles
}

func UsesSharedHomeSkills(ws Store) bool {
	return SkillStorageModeOf(ws) == SkillStorageSharedHome
}
