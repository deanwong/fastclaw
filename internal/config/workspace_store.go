package config

type EnvWorkspaceStore struct {
	Type string // FASTCLAW_WORKSPACE_STORE_TYPE — "catalog" (default); "directfs" is phase 2
	Root string // FASTCLAW_WORKSPACE_STORE_ROOT — used by DirectFS in phase 2
}

type WorkspaceStoreCfg struct {
	Type string `json:"type,omitempty"`
	Root string `json:"root,omitempty"`
}
