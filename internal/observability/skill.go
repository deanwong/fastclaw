package observability

// SkillSyncMeta carries metadata about a bundled-skill install/upgrade/skip operation
// recorded via RuntimeTracer.RecordEvent(ctx, SpanSkillInstallSync, ...).
type SkillSyncMeta struct {
	Name      string
	Operation string // "fresh", "upgrade", "adopt_sidecar", "up_to_date", "user_modified", "skip"
	Path      string
}

// CatalogRefreshMeta carries metadata about a skill catalog refresh.
type CatalogRefreshMeta struct {
	Count         int
	Names         []string
	SkillSetHash  string
	RefreshReason string // "turn_start", "reload_workspace"
}
