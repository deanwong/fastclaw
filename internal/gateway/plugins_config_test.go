package gateway

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadSystemPluginsFromEnvFileAndJSON(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "plugins.json")
	data := []byte(`{
		"enabled": true,
		"entries": {
			"file-plugin": {
				"enabled": true,
				"config": {"topK": 3}
			}
		}
	}`)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("write plugins file: %v", err)
	}
	t.Setenv("FASTCLAW_PLUGINS_FILE", path)
	t.Setenv("FASTCLAW_PLUGINS_JSON", `{
		"enabled": true,
		"entries": {
			"json-plugin": {
				"enabled": false,
				"config": {"mode": "override"}
			}
		}
	}`)

	cfg := readSystemPlugins(nil)
	if !cfg.Enabled {
		t.Fatalf("plugins cfg should be enabled")
	}
	if _, ok := cfg.Entries["file-plugin"]; ok {
		t.Fatalf("FASTCLAW_PLUGINS_JSON should override FASTCLAW_PLUGINS_FILE")
	}
	entry, ok := cfg.Entries["json-plugin"]
	if !ok {
		t.Fatalf("missing json-plugin entry: %+v", cfg.Entries)
	}
	if entry.Enabled {
		t.Fatalf("json-plugin enabled = true, want false")
	}
	if got := entry.Config["mode"]; got != "override" {
		t.Fatalf("json-plugin config mode = %#v", got)
	}
}
