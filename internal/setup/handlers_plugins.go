package setup

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"

	"github.com/fastclaw-ai/fastclaw/internal/config"
)

// --- Plugins ---

func (s *Server) handleListPlugins(w http.ResponseWriter, r *http.Request) {
	cfg, _ := s.loadUserConfig(r)

	// Preferred path: ask the plugin manager for the live view. This
	// correctly reflects manifest-rejection (e.g. mem0 with a broken
	// schema won't appear as a phantom "running" entry) and reports
	// the actual process state rather than deriving it from config.
	if s.plugins != nil {
		infos := s.plugins.PluginsInfo()
		out := make([]map[string]any, 0, len(infos))
		for _, info := range infos {
			enabled := info.Enabled
			if cfg != nil && cfg.Plugins.Entries != nil {
				if pe, ok := cfg.Plugins.Entries[info.ID]; ok {
					enabled = pe.Enabled
				}
			}
			status := "stopped"
			if info.Running {
				status = "running"
			}
			out = append(out, map[string]any{
				"id":           info.ID,
				"name":         info.Name,
				"type":         info.Type,
				"version":      info.Version,
				"description":  info.Description,
				"capabilities": info.Capabilities,
				"status":       status,
				"enabled":      enabled,
				"running":      info.Running,
			})
		}
		jsonResponse(w, http.StatusOK, out)
		return
	}

	// Fallback: manager not wired — scan the plugins directory
	// directly. Status here is derived from config only.
	pluginsDir, err := config.PluginsDir()
	if err != nil {
		jsonResponse(w, http.StatusOK, []any{})
		return
	}
	entries, err := os.ReadDir(pluginsDir)
	if err != nil {
		jsonResponse(w, http.StatusOK, []any{})
		return
	}

	plugins := make([]map[string]any, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		id := entry.Name()

		pluginType := "unknown"
		version := ""
		manifestPath := filepath.Join(pluginsDir, id, "plugin.json")
		if data, readErr := os.ReadFile(manifestPath); readErr == nil {
			var manifest map[string]any
			if json.Unmarshal(data, &manifest) == nil {
				if t, ok := manifest["type"].(string); ok {
					pluginType = t
				}
				if v, ok := manifest["version"].(string); ok {
					version = v
				}
			}
		}

		enabled := false
		if cfg != nil && cfg.Plugins.Entries != nil {
			if pe, ok := cfg.Plugins.Entries[id]; ok {
				enabled = pe.Enabled
			}
		}

		status := "stopped"
		if enabled {
			status = "running"
		}

		plugins = append(plugins, map[string]any{
			"id":      id,
			"type":    pluginType,
			"version": version,
			"status":  status,
			"enabled": enabled,
		})
	}
	jsonResponse(w, http.StatusOK, plugins)
}

// handleListHookPlugins returns the discoverable hook-type plugins
// for use in per-agent plugin toggles on the Context page. Read-only,
// not admin-gated (agent owners need to see the available plugins to
// pick which to enable on their agents) — it deliberately leaves out
// the per-plugin runtime state (running/stopped) the admin /api/plugins
// endpoint exposes.
func (s *Server) handleListHookPlugins(w http.ResponseWriter, r *http.Request) {
	// Prefer the manager view so a plugin whose manifest failed to
	// load doesn't linger in the per-agent hook picker.
	if s.plugins != nil {
		infos := s.plugins.PluginsInfo()
		out := make([]map[string]any, 0, len(infos))
		for _, info := range infos {
			isHook := info.Type == "hook"
			for _, c := range info.Capabilities {
				if c == "hook" {
					isHook = true
					break
				}
			}
			if !isHook {
				continue
			}
			out = append(out, map[string]any{
				"id":          info.ID,
				"name":        info.Name,
				"description": info.Description,
				"version":     info.Version,
			})
		}
		jsonResponse(w, http.StatusOK, out)
		return
	}

	pluginsDir, err := config.PluginsDir()
	if err != nil {
		jsonResponse(w, http.StatusOK, []any{})
		return
	}
	entries, err := os.ReadDir(pluginsDir)
	if err != nil {
		jsonResponse(w, http.StatusOK, []any{})
		return
	}
	out := make([]map[string]any, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		id := entry.Name()
		manifestPath := filepath.Join(pluginsDir, id, "plugin.json")
		data, err := os.ReadFile(manifestPath)
		if err != nil {
			continue
		}
		var manifest map[string]any
		if err := json.Unmarshal(data, &manifest); err != nil {
			continue
		}
		// Filter on either Type=="hook" OR capabilities containing "hook".
		// Older plugins use Type alone; newer ones may declare multiple
		// capabilities (e.g. a plugin that's both a tool AND a hook).
		isHook := false
		if t, ok := manifest["type"].(string); ok && t == "hook" {
			isHook = true
		}
		if caps, ok := manifest["capabilities"].([]any); ok && !isHook {
			for _, c := range caps {
				if s, ok := c.(string); ok && s == "hook" {
					isHook = true
					break
				}
			}
		}
		if !isHook {
			continue
		}
		out = append(out, map[string]any{
			"id":          id,
			"name":        manifest["name"],
			"description": manifest["description"],
			"version":     manifest["version"],
		})
	}
	jsonResponse(w, http.StatusOK, out)
}

func (s *Server) handleUpdatePlugin(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Enabled *bool                  `json:"enabled,omitempty"`
		Config  map[string]interface{} `json:"config,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid request"})
		return
	}

	cfg, err := s.loadUserConfig(r)
	if err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}

	if cfg.Plugins.Entries == nil {
		cfg.Plugins.Entries = make(map[string]config.PluginEntryCfg)
	}
	entry := cfg.Plugins.Entries[id]
	if req.Enabled != nil {
		entry.Enabled = *req.Enabled
	}
	if req.Config != nil {
		entry.Config = req.Config
	}
	cfg.Plugins.Entries[id] = entry

	if err := s.saveUserConfig(r, cfg); err != nil {
		jsonResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}

	// Apply the change to the live plugin manager. Without this the UI
	// would report success and the config would be persisted, but the
	// running process wouldn't reflect the new enabled/config values
	// until the next fastclaw restart. See review §2.2.
	if s.plugins != nil {
		if err := s.plugins.UpdatePluginConfig(r.Context(), id, entry.Enabled, entry.Config); err != nil {
			jsonResponse(w, http.StatusOK, map[string]any{
				"ok":      true,
				"warning": "config saved but hot-reload failed: " + err.Error(),
			})
			return
		}
	}

	jsonResponse(w, http.StatusOK, map[string]any{"ok": true})
}
