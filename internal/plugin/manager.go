package plugin

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/agent/tools"
	"github.com/fastclaw-ai/fastclaw/internal/bus"
)

const shutdownTimeout = 5 * time.Second

// defaultChatSendDelay is the small async delay applied before pushing
// a plugin's chat.send into bus.Outbound — see the comment at the
// chat.send case in handleNotification for the ordering rationale.
const defaultChatSendDelay = 50 * time.Millisecond

func pluginChatSendDelay() time.Duration {
	v := os.Getenv("FASTCLAW_PLUGIN_CHAT_SEND_DELAY_MS")
	if v == "" {
		return defaultChatSendDelay
	}
	ms, err := strconv.Atoi(v)
	if err != nil || ms < 0 {
		return defaultChatSendDelay
	}
	return time.Duration(ms) * time.Millisecond
}

// Manifest is the plugin.json descriptor.
type Manifest struct {
	ID           string                       `json:"id"`
	Name         string                       `json:"name"`
	Version      string                       `json:"version"`
	Description  string                       `json:"description"`
	Type         string                       `json:"type"` // channel, tool, provider, hook
	Command      CommandSpec                  `json:"command"`
	Capabilities []string                     `json:"capabilities,omitempty"`
	ConfigSchema map[string]ManifestConfigDef `json:"config,omitempty"`

	// ProtocolVersion is optional. When set, must equal the host's
	// ProtocolVersion or the plugin refuses to load. Leave empty on
	// plugins that speak the current protocol implicitly.
	ProtocolVersion string `json:"protocolVersion,omitempty"`
	// MinHostVersion is optional. When set and the host version is
	// available and parseable, the manifest is rejected if the host
	// version is older. String form (semver-ish); loose comparison.
	MinHostVersion string `json:"minHostVersion,omitempty"`

	Dir string `json:"-"` // directory containing the plugin
}

// CommandSpec is the parsed launch command from plugin.json. It
// accepts two JSON forms:
//
//  1. string: "python3 plugin.py"
//     Parsed with a POSIX-style shell tokenizer that respects double
//     quotes, single quotes, and backslash escapes. Handles spaces in
//     paths ("/opt/my app/bin/py" plugin.py) without shell-out.
//
//  2. array:  ["python3", "plugin.py"]
//     Used verbatim. Preferred when any argument contains characters
//     that would need escaping.
type CommandSpec []string

// UnmarshalJSON accepts either the string or array form.
func (c *CommandSpec) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return fmt.Errorf("command: empty")
	}
	if trimmed[0] == '[' {
		var parts []string
		if err := json.Unmarshal(data, &parts); err != nil {
			return fmt.Errorf("command: %w", err)
		}
		*c = parts
		return nil
	}
	var raw string
	if err := json.Unmarshal(data, &raw); err != nil {
		return fmt.Errorf("command: %w", err)
	}
	parts, err := shellSplit(raw)
	if err != nil {
		return fmt.Errorf("command: %w", err)
	}
	*c = parts
	return nil
}

// shellSplit is a minimal POSIX-style tokenizer. Enough for plugin
// commands: double quotes, single quotes, backslash escapes. Does not
// try to expand variables or globs — those aren't meaningful when we
// launch the plugin with exec.Command directly.
func shellSplit(s string) ([]string, error) {
	var (
		parts   []string
		buf     []rune
		inSQ    bool
		inDQ    bool
		hasTok  bool
	)
	flush := func() {
		if hasTok {
			parts = append(parts, string(buf))
			buf = buf[:0]
			hasTok = false
		}
	}
	runes := []rune(s)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch {
		case inSQ:
			if r == '\'' {
				inSQ = false
				continue
			}
			buf = append(buf, r)
			hasTok = true
		case inDQ:
			if r == '\\' && i+1 < len(runes) {
				next := runes[i+1]
				if next == '"' || next == '\\' || next == '$' || next == '`' {
					buf = append(buf, next)
					hasTok = true
					i++
					continue
				}
				buf = append(buf, r)
				hasTok = true
				continue
			}
			if r == '"' {
				inDQ = false
				continue
			}
			buf = append(buf, r)
			hasTok = true
		default:
			switch r {
			case '\'':
				inSQ = true
				hasTok = true
			case '"':
				inDQ = true
				hasTok = true
			case '\\':
				if i+1 < len(runes) {
					i++
					buf = append(buf, runes[i])
					hasTok = true
				}
			case ' ', '\t', '\n':
				flush()
			default:
				buf = append(buf, r)
				hasTok = true
			}
		}
	}
	if inSQ || inDQ {
		return nil, fmt.Errorf("unterminated quote")
	}
	flush()
	return parts, nil
}

// ManifestConfigDef describes a config field in plugin.json.
//
// It supports two forms in the JSON manifest:
//
//  1. Struct form (preferred):
//     "topK": {"type": "number", "default": 5, "required": false, "sensitive": false}
//
//  2. Bare-value form (legacy):
//     "topK": 5
//     "url":  "http://127.0.0.1:8100"
//
// The bare-value form is normalized so Default carries the raw JSON
// value (5, "http://...") and Type is inferred from the JSON kind
// ("number", "string", "boolean", "object", "array"). This keeps
// numeric/boolean defaults typed rather than string-coerced.
type ManifestConfigDef struct {
	Type      string          `json:"type"`
	Required  bool            `json:"required,omitempty"`
	Sensitive bool            `json:"sensitive,omitempty"`
	Default   json.RawMessage `json:"default,omitempty"`
}

// UnmarshalJSON accepts either the struct form or a bare default value.
func (d *ManifestConfigDef) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) > 0 && trimmed[0] == '{' {
		type raw ManifestConfigDef
		var r raw
		if err := json.Unmarshal(data, &r); err != nil {
			return err
		}
		*d = ManifestConfigDef(r)
		return nil
	}
	// Bare value: keep it as Default, infer Type.
	d.Default = append(d.Default[:0], trimmed...)
	d.Type = inferJSONType(trimmed)
	return nil
}

func inferJSONType(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	switch raw[0] {
	case '"':
		return "string"
	case 't', 'f':
		return "boolean"
	case 'n':
		return ""
	case '[':
		return "array"
	case '{':
		return "object"
	default:
		return "number"
	}
}

// PluginInstance holds a loaded plugin's manifest, process, and runtime state.
type PluginInstance struct {
	Manifest *Manifest
	Process  *Process
	Config   map[string]interface{}
	Enabled  bool
}

// Manager discovers, loads, and manages plugin lifecycles.
type Manager struct {
	plugins map[string]*PluginInstance
	bus     *bus.MessageBus
	host    HostInfo
	mu      sync.RWMutex
}

// DefaultHostInfo is applied to every Manager created via NewManager
// unless overridden by SetHostInfo. The cmd layer writes this once at
// process start so plugin manifests discovered during gateway.New()
// see the correct host version for minHostVersion checks.
var DefaultHostInfo HostInfo

// NewManager creates a plugin manager.
func NewManager(mb *bus.MessageBus) *Manager {
	return &Manager{
		plugins: make(map[string]*PluginInstance),
		bus:     mb,
		host:    DefaultHostInfo,
	}
}

// SetHostInfo records the host process's identity (fastclaw name +
// build version). Optional — when set, it is forwarded to plugins in
// the initialize call and used by manifest.minHostVersion checks.
func (m *Manager) SetHostInfo(info HostInfo) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.host = info
}

// Discover scans directories for plugin.json files and loads manifests.
func (m *Manager) Discover(paths []string) error {
	for _, dir := range paths {
		dir = expandHome(dir)
		entries, err := os.ReadDir(dir)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			slog.Warn("plugin: cannot read directory", "path", dir, "error", err)
			continue
		}

		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			pluginDir := filepath.Join(dir, entry.Name())
			manifest, err := loadManifest(pluginDir)
			if err != nil {
				// Fail loud rather than silently skipping — a broken
				// manifest here means the plugin is invisible in the UI
				// and cannot be enabled or debugged.
				slog.Error("plugin: manifest rejected", "path", pluginDir, "error", err)
				continue
			}
			if err := m.checkCompatibility(manifest); err != nil {
				slog.Error("plugin: incompatible manifest", "path", pluginDir, "error", err)
				continue
			}

			m.mu.Lock()
			if existing, dup := m.plugins[manifest.ID]; dup {
				slog.Warn("plugin: duplicate id, overriding earlier entry",
					"id", manifest.ID,
					"previous", existing.Manifest.Dir,
					"new", manifest.Dir)
			}
			m.plugins[manifest.ID] = &PluginInstance{
				Manifest: manifest,
				Enabled:  true,
			}
			m.mu.Unlock()

			slog.Info("plugin: discovered", "id", manifest.ID, "type", manifest.Type, "version", manifest.Version)
		}
	}
	return nil
}

// ApplyConfig sets per-plugin config and enabled state from the user's configuration.
func (m *Manager) ApplyConfig(entries map[string]PluginEntryCfg) {
	m.mu.Lock()
	defer m.mu.Unlock()

	for id, entry := range entries {
		inst, ok := m.plugins[id]
		if !ok {
			continue
		}
		inst.Enabled = entry.Enabled
		inst.Config = entry.Config
	}
}

// StartAll starts all enabled plugins and sends initialize.
func (m *Manager) StartAll(ctx context.Context) error {
	m.mu.RLock()
	defer m.mu.RUnlock()

	for id, inst := range m.plugins {
		if !inst.Enabled {
			slog.Info("plugin: skipping disabled", "id", id)
			continue
		}

		proc := NewProcess(inst.Manifest)
		inst.Process = proc

		// Set notification handler for inbound messages
		proc.SetNotifyHandler(func(n Notification) {
			m.handleNotification(id, n)
		})

		if err := proc.Start(ctx); err != nil {
			slog.Error("plugin: failed to start", "id", id, "error", err)
			continue
		}

		// Send initialize with config
		cfg := inst.Config
		if cfg == nil {
			cfg = make(map[string]interface{})
		}
		initParams := m.buildInitializeParams(cfg)
		raw, err := proc.Call(ctx, MethodInitialize, initParams)
		if err != nil {
			slog.Error("plugin: initialize failed", "id", id, "error", err)
			proc.Stop(shutdownTimeout)
			continue
		}
		m.logInitializeResult(id, raw)

		slog.Info("plugin: started", "id", id)
	}
	return nil
}

// StopAll gracefully stops all running plugins.
func (m *Manager) StopAll() {
	m.mu.RLock()
	defer m.mu.RUnlock()

	for id, inst := range m.plugins {
		if inst.Process != nil && inst.Process.IsRunning() {
			slog.Info("plugin: stopping", "id", id)
			inst.Process.Stop(shutdownTimeout)
		}
	}
}

// Plugins returns all discovered plugin instances.
func (m *Manager) Plugins() []*PluginInstance {
	m.mu.RLock()
	defer m.mu.RUnlock()

	result := make([]*PluginInstance, 0, len(m.plugins))
	for _, inst := range m.plugins {
		result = append(result, inst)
	}
	return result
}

// UpdatePluginConfig hot-applies a config/enabled change to a single
// plugin. If enabled goes false the running process is stopped; if
// enabled is true the process is restarted with the new config, so
// initialize sees the fresh values. Safe to call on plugins that are
// currently stopped.
func (m *Manager) UpdatePluginConfig(ctx context.Context, id string, enabled bool, cfg map[string]interface{}) error {
	m.mu.Lock()
	inst, ok := m.plugins[id]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("plugin %s: not discovered", id)
	}
	inst.Enabled = enabled
	inst.Config = cfg
	prev := inst.Process
	m.mu.Unlock()

	if prev != nil && prev.IsRunning() {
		prev.Stop(shutdownTimeout)
	}
	if !enabled {
		return nil
	}

	proc := NewProcess(inst.Manifest)
	proc.SetNotifyHandler(func(n Notification) {
		m.handleNotification(id, n)
	})
	m.mu.Lock()
	inst.Process = proc
	m.mu.Unlock()

	if err := proc.Start(ctx); err != nil {
		return fmt.Errorf("plugin %s: start: %w", id, err)
	}
	initCfg := cfg
	if initCfg == nil {
		initCfg = map[string]interface{}{}
	}
	raw, err := proc.Call(ctx, MethodInitialize, m.buildInitializeParams(initCfg))
	if err != nil {
		proc.Stop(shutdownTimeout)
		return fmt.Errorf("plugin %s: initialize: %w", id, err)
	}
	m.logInitializeResult(id, raw)
	return nil
}

// buildInitializeParams assembles the InitializeParams with the
// current host meta and protocol version snapshot.
func (m *Manager) buildInitializeParams(cfg map[string]interface{}) InitializeParams {
	m.mu.RLock()
	host := m.host
	m.mu.RUnlock()
	return InitializeParams{
		ProtocolVersion: ProtocolVersion,
		Host:            host,
		Config:          cfg,
	}
}

// logInitializeResult parses an initialize response (best-effort) and
// warns if the plugin echoes a different protocol version. A plugin
// that doesn't return the new shape is fine — its result will have an
// empty ProtocolVersion which is treated as "no opinion".
func (m *Manager) logInitializeResult(id string, raw json.RawMessage) {
	if len(raw) == 0 {
		return
	}
	var res InitializeResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return
	}
	if res.ProtocolVersion != "" && res.ProtocolVersion != ProtocolVersion {
		slog.Warn("plugin: protocol version mismatch",
			"plugin", id,
			"pluginVersion", res.ProtocolVersion,
			"hostVersion", ProtocolVersion)
	}
}

// Plugin returns a specific plugin by ID.
func (m *Manager) Plugin(id string) *PluginInstance {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.plugins[id]
}

// ChannelPlugins returns all running plugins that provide channel capability.
func (m *Manager) ChannelPlugins() []*PluginInstance {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var result []*PluginInstance
	for _, inst := range m.plugins {
		if !inst.Enabled || inst.Process == nil || !inst.Process.IsRunning() {
			continue
		}
		if hasCapability(inst.Manifest, "channel") {
			result = append(result, inst)
		}
	}
	return result
}

// ToolPlugins returns all running plugins that provide tool capability.
func (m *Manager) ToolPlugins() []*PluginInstance {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var result []*PluginInstance
	for _, inst := range m.plugins {
		if !inst.Enabled || inst.Process == nil || !inst.Process.IsRunning() {
			continue
		}
		if hasCapability(inst.Manifest, "tool") {
			result = append(result, inst)
		}
	}
	return result
}

// HookPlugins returns all running plugins that provide hook capability.
func (m *Manager) HookPlugins() []*PluginInstance {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var result []*PluginInstance
	for _, inst := range m.plugins {
		if !inst.Enabled || inst.Process == nil || !inst.Process.IsRunning() {
			continue
		}
		if hasCapability(inst.Manifest, "hook") {
			result = append(result, inst)
		}
	}
	return result
}

// ListTools queries a plugin for its available tools.
func (m *Manager) ListTools(ctx context.Context, pluginID string) ([]ToolDef, error) {
	inst := m.Plugin(pluginID)
	if inst == nil || inst.Process == nil || !inst.Process.IsRunning() {
		return nil, fmt.Errorf("plugin %s not running", pluginID)
	}

	result, err := inst.Process.Call(ctx, MethodToolList, nil)
	if err != nil {
		return nil, err
	}

	var toolResult ToolListResult
	if err := json.Unmarshal(result, &toolResult); err != nil {
		return nil, fmt.Errorf("parse tool.list response: %w", err)
	}
	return toolResult.Tools, nil
}

// ExecuteTool calls a tool on a specific plugin.
func (m *Manager) ExecuteTool(ctx context.Context, pluginID, toolName string, args map[string]interface{}) (string, error) {
	inst := m.Plugin(pluginID)
	if inst == nil || inst.Process == nil || !inst.Process.IsRunning() {
		return "", fmt.Errorf("plugin %s not running", pluginID)
	}

	params := ToolExecuteParams{Name: toolName, Args: args}
	if tc, ok := tools.InvocationContextFromContext(ctx); ok {
		params.Context = map[string]string{
			"agentName": tc.AgentName,
			"userId":    tc.UserID,
			"channel":   tc.Channel,
			"accountId": tc.AccountID,
			"chatId":    tc.ChatID,
		}
	}
	result, err := inst.Process.Call(ctx, MethodToolExecute, params)
	if err != nil {
		return "", err
	}

	var toolResult ToolExecuteResult
	if err := json.Unmarshal(result, &toolResult); err != nil {
		return "", fmt.Errorf("parse tool.execute response: %w", err)
	}
	return toolResult.Result, nil
}

// ListProviders queries a plugin for the tool-provider slots it fills.
// Plugins that don't implement provider.list return the JSON-RPC
// "method not found" error (-32601) — that is treated as "zero
// providers". Any other error (transport failure, malformed reply,
// context timeout) is propagated so callers can see real problems.
func (m *Manager) ListProviders(ctx context.Context, pluginID string) ([]ProviderDef, error) {
	inst := m.Plugin(pluginID)
	if inst == nil || inst.Process == nil || !inst.Process.IsRunning() {
		return nil, fmt.Errorf("plugin %s not running", pluginID)
	}
	result, err := inst.Process.Call(ctx, MethodProviderList, nil)
	if err != nil {
		if isMethodNotFound(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("plugin %s: provider.list: %w", pluginID, err)
	}
	var listResult ProviderListResult
	if err := json.Unmarshal(result, &listResult); err != nil {
		return nil, fmt.Errorf("parse provider.list response: %w", err)
	}
	return listResult.Providers, nil
}

// isMethodNotFound reports whether err is the JSON-RPC method-not-found
// error (-32601), the only case ListProviders should silently tolerate.
func isMethodNotFound(err error) bool {
	var rpcErr *RPCError
	if errors.As(err, &rpcErr) {
		return rpcErr.Code == -32601
	}
	return false
}

// ExecuteProvider invokes one of a plugin's registered providers.
func (m *Manager) ExecuteProvider(ctx context.Context, pluginID string, params ProviderExecuteParams) (ProviderExecuteResult, error) {
	inst := m.Plugin(pluginID)
	if inst == nil || inst.Process == nil || !inst.Process.IsRunning() {
		return ProviderExecuteResult{}, fmt.Errorf("plugin %s not running", pluginID)
	}
	result, err := inst.Process.Call(ctx, MethodProviderExecute, params)
	if err != nil {
		return ProviderExecuteResult{}, err
	}
	var out ProviderExecuteResult
	if err := json.Unmarshal(result, &out); err != nil {
		return ProviderExecuteResult{}, fmt.Errorf("parse provider.execute response: %w", err)
	}
	return out, nil
}

// SendToChannel sends a message through a channel plugin.
func (m *Manager) SendToChannel(ctx context.Context, pluginID, chatID, text string) error {
	inst := m.Plugin(pluginID)
	if inst == nil || inst.Process == nil || !inst.Process.IsRunning() {
		return fmt.Errorf("plugin %s not running", pluginID)
	}

	params := ChannelSendParams{ChatID: chatID, Text: text}
	_, err := inst.Process.Call(ctx, MethodChannelSend, params)
	return err
}

// handleNotification processes notifications from plugins.
func (m *Manager) handleNotification(pluginID string, n Notification) {
	switch n.Method {
	case MethodMessageInbound:
		var params InboundMessageParams
		if err := json.Unmarshal(n.Params, &params); err != nil {
			slog.Warn("plugin: invalid inbound message", "plugin", pluginID, "error", err)
			return
		}

		channel := params.Channel
		if channel == "" {
			channel = "plugin:" + pluginID
		}
		peerKind := params.PeerKind
		if peerKind == "" {
			peerKind = "dm"
		}

		m.bus.Inbound <- bus.InboundMessage{
			Channel:    channel,
			ChatID:     params.ChatID,
			UserID:     params.UserID,
			Text:       params.Text,
			PeerKind:   peerKind,
			SenderName: params.SenderName,
		}

		slog.Info("plugin: inbound message", "plugin", pluginID, "channel", channel, "chat_id", params.ChatID)

	case MethodChatSend:
		var params ChatSendParams
		if err := json.Unmarshal(n.Params, &params); err != nil {
			slog.Warn("plugin: invalid chat.send", "plugin", pluginID, "error", err)
			return
		}
		if params.Channel == "" || params.ChatID == "" {
			slog.Warn("plugin: chat.send missing channel/chatId", "plugin", pluginID)
			return
		}
		items := make([]bus.MediaItem, 0, len(params.Media))
		for _, m := range params.Media {
			data, err := base64.StdEncoding.DecodeString(m.BytesB64)
			if err != nil {
				slog.Warn("plugin: chat.send media base64 decode failed",
					"plugin", pluginID, "filename", m.Filename, "error", err)
				continue
			}
			items = append(items, bus.MediaItem{
				Filename:    m.Filename,
				ContentType: m.ContentType,
				Bytes:       data,
			})
		}
		out := bus.OutboundMessage{
			Channel:    params.Channel,
			AccountID:  params.AccountID,
			AgentID:    params.AgentID,
			ChatID:     params.ChatID,
			Text:       params.Text,
			MediaItems: items,
		}
		// Ordering vs the agent's main reply: PostTurn hook fires
		// while the agent loop is still finishing, so when a plugin
		// reacts to PostTurn and calls chat.send right away, the
		// gateway hasn't yet pushed the agent's reply onto
		// bus.Outbound. Without the delay below, a fast plugin can
		// win the race and the chatter sees the plugin's follow-up
		// bubble BEFORE the agent's actual reply.
		//
		// The gateway's bus.Outbound enqueue is sub-millisecond once
		// HandleMessage returns. A short async delay here is enough
		// to let it win in practice. Async so the plugin's stdout
		// reader isn't blocked. Tunable via FASTCLAW_PLUGIN_CHAT_SEND_DELAY_MS;
		// set 0 to disable the delay entirely.
		delay := pluginChatSendDelay()
		go func() {
			if delay > 0 {
				time.Sleep(delay)
			}
			select {
			case m.bus.Outbound <- out:
				slog.Info("plugin: chat.send dispatched",
					"plugin", pluginID, "channel", out.Channel,
					"chat_id", out.ChatID, "text_len", len(out.Text),
					"media_count", len(out.MediaItems))
			default:
				slog.Warn("plugin: chat.send dropped — bus.Outbound full",
					"plugin", pluginID, "channel", out.Channel, "chat_id", out.ChatID)
			}
		}()

	default:
		slog.Debug("plugin: unhandled notification", "plugin", pluginID, "method", n.Method)
	}
}

// PluginEntryCfg is the per-plugin configuration from the user's config file.
type PluginEntryCfg struct {
	Enabled bool                   `json:"enabled"`
	Config  map[string]interface{} `json:"config,omitempty"`
}

// checkCompatibility applies manifest-declared version constraints.
//
//   - protocolVersion: hard requirement. If declared and it does not
//     match the host's ProtocolVersion the manifest is rejected — a
//     mismatch here means the plugin was written for a different wire
//     shape and would silently misbehave.
//   - minHostVersion: soft check. Only enforced when the host's
//     version is set and parseable; unset/unparseable host version
//     skips the check with a debug log rather than failing closed, so
//     dev builds without an injected version keep working.
func (m *Manager) checkCompatibility(mf *Manifest) error {
	if mf.ProtocolVersion != "" && mf.ProtocolVersion != ProtocolVersion {
		return fmt.Errorf("plugin protocolVersion %q does not match host %q",
			mf.ProtocolVersion, ProtocolVersion)
	}
	if mf.MinHostVersion == "" {
		return nil
	}
	m.mu.RLock()
	hostVer := m.host.Version
	m.mu.RUnlock()
	if hostVer == "" {
		slog.Debug("plugin: minHostVersion declared but host version unset — skipping check",
			"plugin", mf.ID, "minHostVersion", mf.MinHostVersion)
		return nil
	}
	if cmpSemver(hostVer, mf.MinHostVersion) < 0 {
		return fmt.Errorf("plugin requires host version >= %s, running %s",
			mf.MinHostVersion, hostVer)
	}
	return nil
}

// cmpSemver is a loose semver-ish comparison. Splits on "." and
// compares numeric components; trailing "-suffix" tags on the last
// segment are stripped. Returns -1, 0, +1. Missing components on
// either side are treated as 0. Anything unparseable falls back to
// lexicographic comparison of the original strings.
func cmpSemver(a, b string) int {
	aa, aok := parseSemver(a)
	bb, bok := parseSemver(b)
	if !aok || !bok {
		switch {
		case a < b:
			return -1
		case a > b:
			return 1
		default:
			return 0
		}
	}
	for i := 0; i < len(aa) || i < len(bb); i++ {
		var av, bv int
		if i < len(aa) {
			av = aa[i]
		}
		if i < len(bb) {
			bv = bb[i]
		}
		if av < bv {
			return -1
		}
		if av > bv {
			return 1
		}
	}
	return 0
}

func parseSemver(v string) ([]int, bool) {
	v = strings.TrimPrefix(v, "v")
	if idx := strings.IndexAny(v, "-+"); idx >= 0 {
		v = v[:idx]
	}
	if v == "" {
		return nil, false
	}
	parts := strings.Split(v, ".")
	out := make([]int, 0, len(parts))
	for _, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			return nil, false
		}
		out = append(out, n)
	}
	return out, true
}

// loadManifest reads plugin.json from a directory.
func loadManifest(dir string) (*Manifest, error) {
	path := filepath.Join(dir, "plugin.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}

	if m.ID == "" {
		return nil, fmt.Errorf("%s: missing id field", path)
	}
	if len(m.Command) == 0 {
		return nil, fmt.Errorf("%s: missing command field", path)
	}
	// Directory name must match manifest.ID so the HTTP layer (which
	// keys by directory name) and manager (which keys by manifest.ID)
	// see the same identifier. Otherwise enable/disable becomes a
	// silent no-op — see docs/plugin/plugin-review.md §2.1.
	if base := filepath.Base(dir); base != m.ID {
		return nil, fmt.Errorf("%s: manifest.id %q does not match directory name %q", path, m.ID, base)
	}

	m.Dir = dir
	return &m, nil
}

func hasCapability(m *Manifest, cap string) bool {
	// Check capabilities list first
	for _, c := range m.Capabilities {
		if c == cap {
			return true
		}
	}
	// Fall back to type field
	return m.Type == cap
}

func expandHome(path string) string {
	if len(path) > 1 && path[:2] == "~/" {
		home, err := os.UserHomeDir()
		if err != nil {
			return path
		}
		return filepath.Join(home, path[2:])
	}
	return path
}
