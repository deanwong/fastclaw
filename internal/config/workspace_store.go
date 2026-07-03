package config

type EnvWorkspaceStore struct {
	Type string // FASTCLAW_WORKSPACE_STORE_TYPE — only "directfs" is supported
	Root string // FASTCLAW_WORKSPACE_STORE_ROOT — optional DirectFS root override
}

type WorkspaceStoreCfg struct {
	Type string `json:"type,omitempty"`
	Root string `json:"root,omitempty"`
}
