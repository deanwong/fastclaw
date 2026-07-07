package plugin

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestManifestConfigDef_StructForm parses the preferred form where
// each config key maps to a {type,default,required,sensitive} object.
func TestManifestConfigDef_StructForm(t *testing.T) {
	raw := []byte(`{
	  "id": "example",
	  "command": "echo hi",
	  "config": {
	    "topK":       {"type": "number",  "default": 5, "required": false},
	    "apiKey":     {"type": "string",  "default": "", "sensitive": true},
	    "autoRecall": {"type": "boolean", "default": true}
	  }
	}`)
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	topK, ok := m.ConfigSchema["topK"]
	if !ok {
		t.Fatalf("topK missing")
	}
	if topK.Type != "number" {
		t.Errorf("topK.Type = %q, want number", topK.Type)
	}
	if string(topK.Default) != "5" {
		t.Errorf("topK.Default = %q, want 5", string(topK.Default))
	}
	if apiKey := m.ConfigSchema["apiKey"]; !apiKey.Sensitive {
		t.Errorf("apiKey.Sensitive = false, want true")
	}
	if auto := m.ConfigSchema["autoRecall"]; string(auto.Default) != "true" || auto.Type != "boolean" {
		t.Errorf("autoRecall parsed wrong: %+v", auto)
	}
}

// TestManifestConfigDef_BareValueForm parses the legacy form where a
// key maps directly to its default value (the shape mem0 shipped with).
func TestManifestConfigDef_BareValueForm(t *testing.T) {
	raw := []byte(`{
	  "id": "example",
	  "command": "echo hi",
	  "config": {
	    "url":    "http://127.0.0.1:8100",
	    "apiKey": "",
	    "topK":   5
	  }
	}`)
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	cases := []struct {
		key      string
		wantType string
		wantDef  string
	}{
		{"url", "string", `"http://127.0.0.1:8100"`},
		{"apiKey", "string", `""`},
		{"topK", "number", "5"},
	}
	for _, c := range cases {
		got := m.ConfigSchema[c.key]
		if got.Type != c.wantType {
			t.Errorf("%s.Type = %q, want %q", c.key, got.Type, c.wantType)
		}
		if string(got.Default) != c.wantDef {
			t.Errorf("%s.Default = %q, want %q", c.key, string(got.Default), c.wantDef)
		}
	}
}

// TestLoadManifest_RejectsMismatchedDir enforces manifest.id == dir base.
func TestLoadManifest_RejectsMismatchedDir(t *testing.T) {
	tmp := t.TempDir()
	dir := filepath.Join(tmp, "some-directory")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := []byte(`{"id":"different-id","command":"echo hi"}`)
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), body, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := loadManifest(dir); err == nil {
		t.Fatalf("expected error, got nil")
	} else if !strings.Contains(err.Error(), "does not match directory") {
		t.Fatalf("unexpected error: %v", err)
	}
}

// TestLoadManifest_AcceptsRepoPlugins doubles as a lint pass over every
// bundled plugin's plugin.json so a syntax break in one of them can't
// silently disappear the plugin at runtime again (see review §3.1).
func TestLoadManifest_AcceptsRepoPlugins(t *testing.T) {
	// Locate the plugins directory relative to this file.
	here, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	pluginsDir := filepath.Join(here, "..", "..", "plugins")
	entries, err := os.ReadDir(pluginsDir)
	if err != nil {
		t.Skipf("plugins dir not found: %v", err)
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasPrefix(name, "_") || strings.HasPrefix(name, ".") {
			continue
		}
		dir := filepath.Join(pluginsDir, name)
		if _, err := os.Stat(filepath.Join(dir, "plugin.json")); os.IsNotExist(err) {
			continue
		}
		t.Run(name, func(t *testing.T) {
			m, err := loadManifest(dir)
			if err != nil {
				t.Fatalf("loadManifest(%s): %v", dir, err)
			}
			if m.ID != name {
				t.Fatalf("id %q does not match dir %q", m.ID, name)
			}
		})
	}
}
