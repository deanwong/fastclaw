package plugin

import (
	"context"
	"encoding/json"
	"fmt"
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

// TestCommandSpec_ParseBothForms confirms both string and array command
// declarations parse into the same []string.
func TestCommandSpec_ParseBothForms(t *testing.T) {
	cases := []struct {
		name string
		body string
		want []string
	}{
		{"array", `{"command":["python3","plugin.py"]}`, []string{"python3", "plugin.py"}},
		{"string_simple", `{"command":"python3 plugin.py"}`, []string{"python3", "plugin.py"}},
		{"string_spaces_in_quotes", `{"command":"\"/opt/my app/bin/py\" plugin.py"}`,
			[]string{"/opt/my app/bin/py", "plugin.py"}},
		{"string_single_quotes", `{"command":"python3 'weird arg.py'"}`,
			[]string{"python3", "weird arg.py"}},
		{"string_backslash_escape", `{"command":"python3 hello\\ world.py"}`,
			[]string{"python3", "hello world.py"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var m struct {
				Command CommandSpec `json:"command"`
			}
			if err := json.Unmarshal([]byte(c.body), &m); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			got := []string(m.Command)
			if len(got) != len(c.want) {
				t.Fatalf("got %#v want %#v", got, c.want)
			}
			for i := range got {
				if got[i] != c.want[i] {
					t.Errorf("part %d: got %q want %q", i, got[i], c.want[i])
				}
			}
		})
	}
}

// TestCommandSpec_UnterminatedQuoteRejected keeps a syntax error from
// silently collapsing into an empty argv.
func TestCommandSpec_UnterminatedQuoteRejected(t *testing.T) {
	var m struct {
		Command CommandSpec `json:"command"`
	}
	err := json.Unmarshal([]byte(`{"command":"python3 \"broken"}`), &m)
	if err == nil {
		t.Fatalf("expected error, got %#v", m.Command)
	}
}

// TestCmpSemver spot-checks the loose comparator used for
// minHostVersion. Not a full semver implementation — only the pieces
// checkCompatibility relies on.
func TestCmpSemver(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.2.3", "1.2.3", 0},
		{"1.2.4", "1.2.3", 1},
		{"1.2.3", "1.2.4", -1},
		{"1.10.0", "1.9.9", 1},
		{"v1.2.3", "1.2.3", 0},
		{"1.2.3-beta", "1.2.3", 0},
		{"2", "1.9.9", 1},
	}
	for _, c := range cases {
		if got := cmpSemver(c.a, c.b); got != c.want {
			t.Errorf("cmpSemver(%q,%q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

// TestCheckCompatibility_ProtocolAndHost enforces both the hard
// protocol match and the soft minHostVersion check.
func TestCheckCompatibility_ProtocolAndHost(t *testing.T) {
	m := &Manager{host: HostInfo{Version: "1.5.0"}}

	// Empty declarations always pass.
	if err := m.checkCompatibility(&Manifest{ID: "a"}); err != nil {
		t.Errorf("empty manifest rejected: %v", err)
	}

	// Wrong protocolVersion is a hard fail.
	if err := m.checkCompatibility(&Manifest{ID: "a", ProtocolVersion: "1970-01-01"}); err == nil {
		t.Errorf("expected protocol mismatch to reject")
	}

	// Matching protocol + old host: reject.
	if err := m.checkCompatibility(&Manifest{ID: "a", ProtocolVersion: ProtocolVersion, MinHostVersion: "2.0.0"}); err == nil {
		t.Errorf("expected minHostVersion mismatch to reject")
	}

	// Matching protocol + satisfied host: accept.
	if err := m.checkCompatibility(&Manifest{ID: "a", ProtocolVersion: ProtocolVersion, MinHostVersion: "1.0.0"}); err != nil {
		t.Errorf("expected accept, got %v", err)
	}

	// Missing host version: skip minHostVersion (dev builds).
	m2 := &Manager{}
	if err := m2.checkCompatibility(&Manifest{ID: "a", MinHostVersion: "9.9.9"}); err != nil {
		t.Errorf("expected skip when host version unset, got %v", err)
	}
}

// TestIsMethodNotFound only reports true for JSON-RPC error code -32601.
func TestIsMethodNotFound(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"code_-32601", &RPCError{Code: -32601, Message: "method not found"}, true},
		{"code_-32600", &RPCError{Code: -32600, Message: "invalid request"}, false},
		{"non_rpc", context.DeadlineExceeded, false},
		{"wrapped_-32601", fmt.Errorf("wrap: %w", &RPCError{Code: -32601}), true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := isMethodNotFound(c.err); got != c.want {
				t.Errorf("isMethodNotFound(%v) = %v, want %v", c.err, got, c.want)
			}
		})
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
