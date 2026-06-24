package config

type EnvWorkspaceStore struct {
	Type string // FASTCLAW_WORKSPACE_STORE_TYPE — "catalog" (default) or "directfs"
	Root string // FASTCLAW_WORKSPACE_STORE_ROOT — required by DirectFS
}

type WorkspaceStoreCfg struct {
	Type string `json:"type,omitempty"`
	Root string `json:"root,omitempty"`
}
