package config

func (c SessionArchiveCfg) AutoRestoreEnabled() bool {
	return c.AutoRestoreOnAccess == nil || *c.AutoRestoreOnAccess
}
