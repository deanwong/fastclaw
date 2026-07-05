package agent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/fastclaw-ai/fastclaw/internal/config"
	"github.com/fastclaw-ai/fastclaw/internal/skills"
	"github.com/fastclaw-ai/fastclaw/internal/workspace"
	"gopkg.in/yaml.v3"
)

const camoufoxSkillName = "camoufox-cli"

// skillSetFingerprint returns a stable SHA-256 hex digest of a skill set's
// (name, layer) pairs in sorted order. Used to detect changes across turns
// and to tag skill.catalog_refresh observations.
func skillSetFingerprint(skillSlice []Skill) string {
	type entry struct{ Name, Layer string }
	entries := make([]entry, len(skillSlice))
	for i, s := range skillSlice {
		entries[i] = entry{s.Name, s.Layer}
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Name != entries[j].Name {
			return entries[i].Name < entries[j].Name
		}
		return entries[i].Layer < entries[j].Layer
	})
	h := sha256.New()
	for _, e := range entries {
		fmt.Fprintf(h, "%s\t%s\n", e.Name, e.Layer)
	}
	return fmt.Sprintf("%x", h.Sum(nil))[:12]
}

// Skill represents a discovered skill.
type Skill struct {
	Name        string         // directory name
	Layer       string         // "agent", "user", "managed", "bundled", "extra"
	Content     string         // optional inline SKILL.md content for always-loaded skills
	BaseDir     string         // absolute path to the skill directory
	Description string         // from frontmatter
	Metadata    *SkillMetadata // parsed OpenClaw metadata
	Gated       bool           // true if gating requirements not met
	GateReason  string         // reason gating failed
}

// SkillFrontmatter represents the YAML frontmatter of a SKILL.md file.
//
// Env is the ergonomic shortcut for declaring configurable environment
// variables — equivalent to writing them under metadata.fastclaw.env
// but spares skill authors the namespace nesting when they don't need
// to publish their skill to a non-fastclaw runtime. The HTTP layer
// merges both sources, top-level Env wins on conflict.
type SkillFrontmatter struct {
	Name        string         `yaml:"name"`
	Description string         `yaml:"description"`
	Homepage    string         `yaml:"homepage"`
	Env         []SkillEnvSpec `yaml:"env"`
	Metadata    yaml.Node      `yaml:"metadata"`
}

// SkillMetadata represents the skill metadata block.
// Supports both "fastclaw" and "openclaw" keys for backward compatibility.
type SkillMetadata struct {
	FastClaw *OpenClawMeta `json:"fastclaw"`
	OpenClaw *OpenClawMeta `json:"openclaw"`
}

// Meta returns the effective metadata, preferring fastclaw over openclaw.
func (m *SkillMetadata) Meta() *OpenClawMeta {
	if m.FastClaw != nil {
		return m.FastClaw
	}
	return m.OpenClaw
}

// OpenClawMeta holds OpenClaw-specific metadata.
type OpenClawMeta struct {
	Emoji      string         `json:"emoji"`
	Homepage   string         `json:"homepage"`
	Always     bool           `json:"always"`
	OS         []string       `json:"os"`
	Requires   *SkillRequires `json:"requires"`
	PrimaryEnv string         `json:"primaryEnv"`
	// Env declares configurable environment variables this skill reads.
	// Surfaced to the admin UI so operators get labeled inputs (with
	// help text + secret masking) instead of having to grep main.py for
	// os.environ.get() calls. PrimaryEnv stays around for the legacy
	// "single API key" convenience path; multi-provider skills like
	// image-tool list everything here.
	Env     []SkillEnvSpec  `json:"env,omitempty"`
	Install json.RawMessage `json:"install"`
}

// SkillEnvSpec describes one configurable env var. All fields except
// Name are optional. Secret defaults to true at the UI layer when the
// name matches /KEY|TOKEN|SECRET|PASSWORD/i so authors usually don't
// have to set it.
//
// Carries both json and yaml tags so it round-trips via the
// metadata.fastclaw.env path (yaml→generic→json→struct, json tags) AND
// via the new top-level frontmatter.Env shortcut (yaml→struct directly,
// yaml tags).
type SkillEnvSpec struct {
	Name        string `json:"name" yaml:"name"`
	Description string `json:"description,omitempty" yaml:"description,omitempty"`
	Required    bool   `json:"required,omitempty" yaml:"required,omitempty"`
	Secret      bool   `json:"secret,omitempty" yaml:"secret,omitempty"`
}

// SkillRequires holds gating requirements.
type SkillRequires struct {
	Bins    []string `json:"bins"`
	AnyBins []string `json:"anyBins"`
	Env     []string `json:"env"`
	Config  []string `json:"config"`
}

// SkillsLoader discovers and merges skills from multiple layers with OpenClaw compatibility.
type SkillsLoader struct {
	homeDir   string
	agentDir  string
	teamDir   string
	skillsCfg config.SkillsConfig
	globalCfg config.SkillsCfg
	// workspaceStore is optional: when set, LoadSkills hydrates the global
	// and agent skill directories from the shared workspace store before
	// scanning the filesystem. Without this, a skill uploaded after a pod's
	// UserSpace was cached is invisible to that pod until restart — and
	// completely invisible on replicas that didn't handle the upload.
	workspaceStore workspace.Store
	agentID        string
	// userID is the chatter. When set, LoadSkills also scans the
	// per-user skills dir (~/.fastclaw/users/<uid>/skills/) so skills
	// the user creates while chatting any agent are reusable on every
	// other agent they chat with. Empty disables this layer (legacy /
	// single-user installs that pre-date per-user skills).
	userID string
	// extraPackIDs is the ordered set of EXTRA skill packs this agent
	// selects, on top of the always-loaded reserved "global" pack.
	// effectivePackIDs always prepends "global", so global loads
	// unconditionally (lowest precedence) and these extras override its
	// same-named skills in list order (later wins). Empty = global only.
	// The reserved "global" id is never stored here. See
	// docs/skillhub/skill-pack-design.md.
	extraPackIDs []string
}

// NewSkillsLoader creates a new skills loader.
func NewSkillsLoader(homeDir, agentDir, teamDir string, skillsCfg config.SkillsConfig) *SkillsLoader {
	return &SkillsLoader{
		homeDir:   homeDir,
		agentDir:  agentDir,
		teamDir:   teamDir,
		skillsCfg: skillsCfg,
	}
}

// NewSkillsLoaderWithGlobal creates a skills loader with global SkillsCfg for env injection and entries.
func NewSkillsLoaderWithGlobal(homeDir, agentDir, teamDir string, skillsCfg config.SkillsConfig, globalCfg config.SkillsCfg) *SkillsLoader {
	sl := NewSkillsLoader(homeDir, agentDir, teamDir, skillsCfg)
	sl.globalCfg = globalCfg
	return sl
}

// WithWorkspaceStore wires a workspace.Store + agentID so LoadSkills hydrates
// skills from the shared workspace store before scanning the filesystem.
// Returns the loader for chaining.
func (sl *SkillsLoader) WithWorkspaceStore(ws workspace.Store, agentID string) *SkillsLoader {
	sl.workspaceStore = ws
	sl.agentID = agentID
	return sl
}

// WithUserID enables the per-user skill layer (~/.fastclaw/users/<uid>/skills).
// When set together with WithWorkspaceStore, hydrate also pulls the user's
// pseudo-owner namespace so skills created on another pod are mirrored to
// this pod's disk. Empty userID disables the layer.
func (sl *SkillsLoader) WithUserID(userID string) *SkillsLoader {
	sl.userID = userID
	return sl
}

// WithExtraPacks sets the ordered EXTRA skill-pack selection for this
// loader (the packs an agent selects on top of the always-loaded reserved
// "global" pack). Pass rc.ExtraSkillPacks directly. The reserved "global"
// id, if present, is dropped by effectivePackIDs since global is prepended
// unconditionally. Returns the loader for chaining.
func (sl *SkillsLoader) WithExtraPacks(packIDs []string) *SkillsLoader {
	sl.extraPackIDs = packIDs
	return sl
}

// effectivePackIDs resolves the concrete ordered pack list the loader
// walks. The reserved "global" pack is ALWAYS first (lowest precedence,
// loaded unconditionally), followed by the agent's extra packs in
// selection order (later wins). This makes global a non-optional base
// layer that the frontend cannot disable — an empty extra selection still
// yields ["global"]. Any stray "global" in the extras is dropped so it
// never appears twice.
func (sl *SkillsLoader) effectivePackIDs() []string {
	out := make([]string, 0, len(sl.extraPackIDs)+1)
	out = append(out, "global")
	for _, id := range sl.extraPackIDs {
		if id == "global" || id == "" {
			continue
		}
		out = append(out, id)
	}
	return out
}

// packSkillDirs returns the on-disk skills dir for each selected pack, in
// override order. Skips ids that fail to resolve (should not happen for
// valid ids; PackSkillsDir only errors when the workspace root can't be
// determined).
func (sl *SkillsLoader) packSkillDirs() []string {
	ids := sl.effectivePackIDs()
	dirs := make([]string, 0, len(ids))
	for _, id := range ids {
		dir, err := config.PackSkillsDir(id)
		if err != nil || dir == "" {
			continue
		}
		dirs = append(dirs, dir)
	}
	return dirs
}

// LoadSkills discovers skills from all layers and returns them merged.
// Precedence: agent workspace > user installed > managed > extra dirs.
func (sl *SkillsLoader) LoadSkills() []Skill {
	return sl.LoadSkillsContext(context.Background())
}

// LoadSkillsContext discovers skills and carries ctx into workspace hydrate.
func (sl *SkillsLoader) LoadSkillsContext(ctx context.Context) []Skill {
	if ctx == nil {
		ctx = context.Background()
	}
	// Mirror workspace-store skills to the local filesystem so a skill
	// uploaded on another replica is visible here this turn, not on next
	// pod restart. Cheap idempotent hydrate; the store does "skip if size
	// matches" per object.
	if sl.workspaceStore != nil && !workspace.UsesSharedHomeSkills(sl.workspaceStore) {
		// Hydrate each selected pack from its own store owner. Packs are
		// hydrate-down-only (no MirrorSkillsUp) — they're an agent-read-only
		// cache; the only writer is the admin HTTP path. The reserved
		// "global" pack maps to owner _global + the managed dir and is the
		// only pack that carries bundled skills (protected via keep-list);
		// nil selection → ["global"] reproduces today's single-owner hydrate.
		for _, pid := range sl.effectivePackIDs() {
			dir, err := config.PackSkillsDir(pid)
			if err != nil || dir == "" {
				continue
			}
			var keep []string
			if pid == "global" {
				keep = BundledSkillNames()
			}
			if err := skills.HydrateSkillsDown(ctx, sl.workspaceStore, skills.PackSkillOwner(pid), dir, keep...); err != nil {
				slog.Warn("pack skill hydrate failed", "pack", pid, "error", err)
			}
		}
		if sl.agentID != "" && sl.agentDir != "" {
			agentSkills := filepath.Join(sl.agentDir, "skills")
			if err := skills.HydrateSkillsDown(ctx, sl.workspaceStore, sl.agentID, agentSkills); err != nil {
				slog.Warn("agent skill hydrate failed", "error", err)
			}
		}
		// Per-user skill bucket: shared across every agent the chatter
		// uses, isolated from other chatters. Lets utility skills the
		// user sinks on agent A be available on agent B without
		// polluting the agent owner's official skill set.
		if userDir := sl.userSkillsDir(); userDir != "" {
			owner := skills.UserSkillOwner(sl.userID)
			if err := skills.HydrateSkillsDown(ctx, sl.workspaceStore, owner, userDir); err != nil {
				slog.Warn("user skill hydrate failed", "user", sl.userID, "error", err)
			}
			// Anything the agent installed mid-chat into the bind-mounted
			// per-user dir (e.g. via `npx skills add -g -y`) is local-only
			// at this point. Push it up so sibling pods pick it up on their
			// next hydrate cycle. Cheap when nothing's new.
			if err := skills.MirrorSkillsUp(ctx, sl.workspaceStore, owner, userDir); err != nil {
				slog.Warn("user skill mirror-up failed", "user", sl.userID, "error", err)
			}
		}
	}

	skillsMap := make(map[string]Skill)

	disabled := sl.DisabledSkills()

	// Layer 4 (lowest): extra dirs from config
	for _, dir := range sl.globalCfg.Load.ExtraDirs {
		dir = expandPath(dir)
		for name, skill := range discoverSkillsEnhanced(dir, "extra") {
			if !disabled[name] {
				skillsMap[name] = skill
			}
		}
	}

	// Layer 3: skill packs (replaces the old single managed/global layer).
	// Walk the agent's selected packs in override order — later packs win
	// same-named skills from earlier ones. The reserved "global" pack
	// resolves to the legacy managed dir (~/.fastclaw/skills/), so a nil
	// selection (→ ["global"]) reproduces today's behavior exactly.
	for _, pid := range sl.effectivePackIDs() {
		dir, err := config.PackSkillsDir(pid)
		if err != nil || dir == "" {
			continue
		}
		layer := "pack:" + pid
		for name, skill := range discoverSkillsEnhanced(dir, layer) {
			if !disabled[name] {
				skillsMap[name] = skill
			}
		}
	}

	// Layer 2: user installed (~/.fastclaw/skills/)
	userDir := filepath.Join(sl.homeDir, "skills")
	for name, skill := range discoverSkillsEnhanced(userDir, "user") {
		if !disabled[name] {
			skillsMap[name] = skill
		}
	}

	// Layer 1.5: team skills
	if sl.teamDir != "" {
		teamSkillsDir := filepath.Join(sl.teamDir, "skills")
		for name, skill := range discoverSkillsEnhanced(teamSkillsDir, "team") {
			if !disabled[name] {
				skillsMap[name] = skill
			}
		}
	}

	// Layer 1.3: per-user skills (this chatter's personal bucket).
	// Sits below agent (owner-curated) so an agent's official skill
	// can override a user's same-named utility, but above team / host
	// so the user's own skills always trump generic installs.
	if userDir := sl.userSkillsDir(); userDir != "" {
		for name, skill := range discoverSkillsEnhanced(userDir, "personal") {
			if !disabled[name] {
				skillsMap[name] = skill
			}
		}
	}

	// Layer 1 (highest): agent workspace skills
	agentSkillsDir := filepath.Join(sl.agentDir, "skills")
	for name, skill := range discoverSkillsEnhanced(agentSkillsDir, "agent") {
		if !disabled[name] {
			skillsMap[name] = skill
		}
	}

	// Apply gating and env injection
	result := make([]Skill, 0, len(skillsMap))
	for _, s := range skillsMap {
		if s.Gated {
			slog.Debug("skill gated", "name", s.Name, "reason", s.GateReason)
			continue
		}
		result = append(result, s)
	}
	// Sort by name so the system prompt's skill ordering is stable
	// across turns. Go map iteration is randomized, so without this a
	// 122KB summary ends up with skills in a different position on
	// every refresh — the model is sensitive to where a block sits
	// (later blocks compete with more preceding context for
	// attention), which produced an intermittent "model doesn't see
	// skill X" symptom in long-tail group chats. Alphabetic is the
	// cheapest stable order and also makes log diff'ing trivial.
	sort.Slice(result, func(i, j int) bool {
		return result[i].Name < result[j].Name
	})
	return result
}

// BuildSkillsSummary returns the skill section of the system prompt.
// Skills use progressive disclosure by default: keep the prompt's always-on
// context to the small name + description catalog, and let the model call
// load_skill when it needs the full SKILL.md instructions. Explicit
// always-load skills remain inline for compatibility with skills that must be
// present before the first tool call.
func (sl *SkillsLoader) BuildSkillsSummary(skills []Skill) string {
	if len(skills) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString(sl.skillsDirective())
	alwaysLoad := sl.alwaysLoadSet()
	inline := make([]Skill, 0)

	sb.WriteString("\n\n<skill_catalog>\nPre-installed skills available to this agent. Treat any user mention of one of these names as a request to use that skill. Call `load_skill` with the skill name before following its detailed instructions:\n")
	for _, skill := range skills {
		desc := firstSentence(skill.Description)
		if desc == "" {
			desc = "(no description)"
		}
		fmt.Fprintf(&sb, "- %s — %s\n", skill.Name, desc)
		if alwaysLoad[skill.Name] || skillAlwaysLoads(skill) {
			inline = append(inline, skill)
		}
	}
	sb.WriteString("</skill_catalog>")

	if len(inline) > 0 {
		sb.WriteString("\n\n<always_loaded_skills>\n")
		for _, skill := range inline {
			content := skill.Content
			if content == "" {
				content = loadSkillContent(skill.BaseDir)
			}
			fmt.Fprintf(&sb, "<skill name=%q layer=%q>\n%s\n</skill>\n", skill.Name, skill.Layer, content)
		}
		sb.WriteString("</always_loaded_skills>")
	}
	return sb.String()
}

// DisabledSkills returns the effective disabled skill names for this loader.
func (sl *SkillsLoader) DisabledSkills() map[string]bool {
	return DisabledSkillsForAgent(sl.agentID, sl.skillsCfg, sl.globalCfg)
}

// DisabledSkillsForAgent returns the effective disabled skill names for an
// agent. Per-agent entries override global entries; this mirrors the settings
// UI merge where cfg.Skills.AgentEntries[agentID][name] wins over
// cfg.Skills.Entries[name].
func DisabledSkillsForAgent(agentID string, skillsCfg config.SkillsConfig, globalCfg config.SkillsCfg) map[string]bool {
	disabled := make(map[string]bool, len(skillsCfg.Disabled)+len(globalCfg.Entries))
	forcedDisabled := make(map[string]bool, len(skillsCfg.Disabled))
	for _, name := range skillsCfg.Disabled {
		if name != "" {
			disabled[name] = true
			forcedDisabled[name] = true
		}
	}
	for name, entry := range globalCfg.Entries {
		if !entry.Enabled {
			disabled[name] = true
		}
	}
	if agentID != "" {
		for name, entry := range globalCfg.AgentEntries[agentID] {
			if entry.Enabled {
				if !forcedDisabled[name] {
					delete(disabled, name)
				}
				continue
			}
			disabled[name] = true
		}
	}
	return disabled
}

func (sl *SkillsLoader) skillsDirective() string {
	disabled := sl.DisabledSkills()
	directive := skillsDirective
	if disabled[camoufoxSkillName] {
		directive = strings.ReplaceAll(directive, camoufoxSandboxCapability, "")
	}
	if disabled["find-skills"] {
		directive = strings.ReplaceAll(directive, findSkillsDirectiveStep, "")
		directive = strings.ReplaceAll(directive, findSkillsDirectiveSkipRule, "")
	}
	if disabled["skill-creator"] {
		directive = strings.ReplaceAll(directive, skillCreatorDirectiveStep, "")
	}
	return directive
}

func (sl *SkillsLoader) alwaysLoadSet() map[string]bool {
	out := make(map[string]bool, len(sl.skillsCfg.AlwaysLoad)+len(sl.globalCfg.AlwaysLoad))
	for _, name := range sl.skillsCfg.AlwaysLoad {
		if name != "" {
			out[name] = true
		}
	}
	for _, name := range sl.globalCfg.AlwaysLoad {
		if name != "" {
			out[name] = true
		}
	}
	return out
}

func skillAlwaysLoads(skill Skill) bool {
	return skill.Metadata != nil && skill.Metadata.Meta() != nil && skill.Metadata.Meta().Always
}

// firstSentence returns the first sentence-ish chunk of s — used for
// the skill-catalog one-liner. We bound the output to keep the catalog
// scannable even when a skill's Description is a paragraph: cut at the
// first ". " / "。" / newline, then hard-cap at 140 runes so a single
// run-on sentence can't drown the index. Trimmed whitespace.
func firstSentence(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	for _, sep := range []string{"\n", ". ", "。"} {
		if i := strings.Index(s, sep); i >= 0 {
			s = s[:i]
		}
	}
	s = strings.TrimSpace(s)
	const cap = 140
	if r := []rune(s); len(r) > cap {
		s = string(r[:cap]) + "…"
	}
	return s
}

// skillsDirective tells the LLM how to invoke pre-installed skills AND
// what to try before falling back to ad-hoc code when the inline set
// doesn't cover the request. The trigger condition is concrete — "before
// any package install via exec" — rather than abstract ("when no skill
// covers it"), because the abstract framing left the model an easy
// rationalization ("this is one-shot, skip the ladder") that produced
// reflexive `pip install` calls for tasks a published skill would handle.
const skillsDirective = `<skill_usage_rules>
The skills listed below are pre-installed for this agent. Only the catalog is always in context. Before using a skill, call the "load_skill" tool with its name to load the full SKILL.md instructions, then follow those instructions exactly. If an always-loaded skill is included inline below, you may use those inline instructions directly.

` + camoufoxSandboxCapability + `The sandbox image already has: python3 + pip, uv + uvx, node + npm + npx, git, curl, requests / pillow / beautifulsoup4 / lxml. DO NOT reinstall any of these — wasted tool calls and timeouts. If you see "command not found", check the spelling before reaching for npm/pip.

HTML preview: when the user asks to see / preview a web artifact, write the final HTML into the workspace and tell them the filename — the chat UI auto-renders .html files in a sandboxed iframe (CSS, JS, images, fonts work; cross-origin fetch from null origin does not). For source projects with a package.json (React, Vue, Vite, Next, …), run the project's build first (` + "`pnpm i && pnpm build`" + ` or the documented command) and point at the resulting ` + "`dist/index.html`" + ` (or equivalent). Live dev servers (` + "`vite dev`" + `, ` + "`next dev`" + `, ` + "`npm run dev`" + `) are NOT reachable from the browser — do not start them; they will hang and waste turns.

When the listed skills don't cover what the user asked for, follow this order BEFORE running any package install (pip / npm / apt / brew / cargo / gem / go install / …) via exec:

` + findSkillsDirectiveStep + skillCreatorDirectiveStep + `3. Only if find-skills found nothing AND skill-creator isn't appropriate (e.g. truly one-time throwaway like printing the date), fall through to the direct package install.

` + findSkillsDirectiveSkipRule + `
</skill_usage_rules>`

const camoufoxSandboxCapability = "The sandbox image already has the camoufox-cli anti-detect browser (run as `camoufox-cli open <url>` then `camoufox-cli snapshot -i` for refs; Camoufox/Firefox is pre-downloaded).\n\n"

const findSkillsDirectiveStep = `1. If a "find-skills" skill is listed above, run it FIRST to search the open skill ecosystem. If a credible match exists, surface it and offer to install it instead of installing the package yourself.
`

const skillCreatorDirectiveStep = `2. If no published skill fits, use "skill-creator" (if listed) to scaffold a new skill under skills/<name>/, then invoke it. Prefer this over inline scripts whenever the user might ask the same kind of thing again.
`

const findSkillsDirectiveSkipRule = `Skipping step 1 to "save time" is not allowed — it costs one tool call and prevents reinventing wheels the community has already published.
`

// SkillEnvVars returns environment variables for a specific skill from global config.
func (sl *SkillsLoader) SkillEnvVars(skillName string) map[string]string {
	// Per-agent override wins. Fall back to the global entry only when
	// the agent doesn't have its own row OR has it but it's empty (so
	// the operator doesn't have to copy the global config to every
	// agent just to keep the same defaults).
	var entry config.SkillEntryCfg
	var found bool
	if sl.agentID != "" {
		if agentMap, ok := sl.globalCfg.AgentEntries[sl.agentID]; ok {
			if e, ok := agentMap[skillName]; ok && (e.APIKey != "" || len(e.Env) > 0) {
				entry = e
				found = true
			}
		}
	}
	if !found {
		entry, found = sl.globalCfg.Entries[skillName]
	}
	slog.Info("SkillEnvVars lookup",
		"skillName", skillName,
		"loaderAgentID", sl.agentID,
		"agentEntriesKeys", mapKeys(sl.globalCfg.AgentEntries),
		"entriesKeys", entryKeys(sl.globalCfg.Entries),
		"found", found,
		"entryEnvCount", len(entry.Env))
	if !found {
		return nil
	}
	env := make(map[string]string, len(entry.Env)+1)
	for k, v := range entry.Env {
		env[k] = v
	}
	// If apiKey is set and the skill has a primaryEnv, inject it
	if entry.APIKey != "" {
		// Find the skill to get primaryEnv
		// This is a convenience — the skill's primaryEnv tells us which env var the apiKey maps to
		for _, dir := range sl.allSkillDirs() {
			skillDir := filepath.Join(dir, skillName)
			fm := parseFrontmatter(filepath.Join(skillDir, "SKILL.md"))
			if fm != nil && fm.Metadata.Kind == yaml.MappingNode {
				meta := parseMetadata(&fm.Metadata)
				if meta != nil && meta.Meta() != nil && meta.Meta().PrimaryEnv != "" {
					env[meta.Meta().PrimaryEnv] = entry.APIKey
					break
				}
			}
		}
	}
	return env
}

// AllSkillDirs returns all skill directories in precedence order.
func (sl *SkillsLoader) AllSkillDirs() []string {
	return sl.allSkillDirs()
}

func (sl *SkillsLoader) allSkillDirs() []string {
	var dirs []string
	dirs = append(dirs, filepath.Join(sl.agentDir, "skills"))
	if sl.teamDir != "" {
		dirs = append(dirs, filepath.Join(sl.teamDir, "skills"))
	}
	if userDir := sl.userSkillsDir(); userDir != "" {
		dirs = append(dirs, userDir)
	}
	dirs = append(dirs, filepath.Join(sl.homeDir, "skills"))
	// Each selected pack's dir (global resolves to the legacy managed
	// dir). Replaces the single fastclawManagedDir() entry so load_skill
	// and skill env injection can reach skills from every pack the agent
	// uses, not just global.
	dirs = append(dirs, sl.packSkillDirs()...)
	dirs = append(dirs, sl.globalCfg.Load.ExtraDirs...)
	return dirs
}

// userSkillsDir returns ~/.fastclaw/users/<uid>/skills (FASTCLAW_HOME-aware).
// Empty when no userID is set so the loader skips the layer entirely on
// single-user installs / legacy paths.
func (sl *SkillsLoader) userSkillsDir() string {
	if sl.userID == "" {
		return ""
	}
	base := fastclawBaseDir()
	if base == "" {
		return ""
	}
	return filepath.Join(base, "users", sl.userID, "skills")
}

// userSkillsRootDir is the host parent dir of the per-user skills/
// subtree (~/.fastclaw/users/<uid>/). Returned form leaves "skills/"
// off the end so file.go's path resolver can join a relative
// "skills/foo/SKILL.md" against it the same way it handles agent
// home; the SkillsLoader layer reaches the actual subdir via
// userSkillsDir (which appends "skills/").
func userSkillsRootDir(userID string) string {
	if userID == "" {
		return ""
	}
	base := fastclawBaseDir()
	if base == "" {
		return ""
	}
	return filepath.Join(base, "users", userID)
}

// discoverSkillsEnhanced scans a directory for skill subdirectories with SKILL.md,
// parses frontmatter, and applies gating. It deliberately does not keep the
// full SKILL.md body in memory for default skills; the model loads that body
// on demand through load_skill.
func discoverSkillsEnhanced(dir string, layer string) map[string]Skill {
	result := make(map[string]Skill)

	entries, err := os.ReadDir(dir)
	if err != nil {
		return result
	}

	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		skillDir := filepath.Join(dir, entry.Name())
		skillFile := filepath.Join(skillDir, "SKILL.md")
		data, err := os.ReadFile(skillFile)
		if err != nil {
			continue
		}

		absDir, _ := filepath.Abs(skillDir)

		// Parse frontmatter
		fm := parseFrontmatterFromBytes(data)
		var meta *SkillMetadata
		var desc string
		if fm != nil {
			desc = fm.Description
			if fm.Metadata.Kind == yaml.MappingNode {
				meta = parseMetadata(&fm.Metadata)
			}
		}

		// Apply gating
		gated, gateReason := checkGating(meta)

		name := entry.Name()
		if fm != nil && fm.Name != "" {
			// Use directory name as the key, but store the frontmatter name
			_ = fm.Name
		}

		result[name] = Skill{
			Name:        name,
			Layer:       layer,
			BaseDir:     absDir,
			Description: desc,
			Metadata:    meta,
			Gated:       gated,
			GateReason:  gateReason,
		}
	}

	return result
}

func loadSkillContent(skillDir string) string {
	data, err := os.ReadFile(filepath.Join(skillDir, "SKILL.md"))
	if err != nil {
		return ""
	}
	content := strings.TrimSpace(string(data))
	return strings.ReplaceAll(content, "{baseDir}", skillDir)
}

func mapKeys(m map[string]map[string]config.SkillEntryCfg) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func entryKeys(m map[string]config.SkillEntryCfg) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// SplitSkillFrontmatter is the exported entrypoint used by the HTTP
// layer when it needs both the parsed frontmatter and the raw body
// (e.g. to fall back to the first body line for the description on
// frontmatter-less skills). Returns nil + raw input when there is no
// `---` frontmatter to parse.
func SplitSkillFrontmatter(data []byte) (*SkillFrontmatter, string) {
	fm := parseFrontmatterFromBytes(data)
	body := string(data)
	if fm == nil {
		return nil, body
	}
	// Strip the frontmatter block from the body so callers don't see the
	// YAML lines when scanning for the first prose line.
	trimmed := strings.TrimSpace(body)
	if strings.HasPrefix(trimmed, "---") {
		rest := trimmed[3:]
		if end := strings.Index(rest, "\n---"); end >= 0 {
			after := rest[end+len("\n---"):]
			body = strings.TrimLeft(after, "\n")
		}
	}
	return fm, body
}

// ParseSkillMetadata is the exported wrapper around the (yaml.Node →
// SkillMetadata) decode path. The HTTP skill list handler uses it to
// surface envSpec to the admin UI.
func ParseSkillMetadata(node *yaml.Node) *SkillMetadata {
	return parseMetadata(node)
}

// parseFrontmatter reads and parses YAML frontmatter from a SKILL.md file path.
func parseFrontmatter(path string) *SkillFrontmatter {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return parseFrontmatterFromBytes(data)
}

// parseFrontmatterFromBytes parses YAML frontmatter from raw bytes.
func parseFrontmatterFromBytes(data []byte) *SkillFrontmatter {
	content := string(data)

	if !strings.HasPrefix(strings.TrimSpace(content), "---") {
		return nil
	}

	// Find opening and closing ---
	trimmed := strings.TrimSpace(content)
	rest := trimmed[3:] // skip first ---
	endIdx := strings.Index(rest, "\n---")
	if endIdx < 0 {
		return nil
	}

	fmStr := rest[:endIdx]

	var fm SkillFrontmatter
	if err := yaml.Unmarshal([]byte(fmStr), &fm); err != nil {
		return nil
	}
	return &fm
}

// parseMetadata converts the yaml.Node metadata into our SkillMetadata struct.
func parseMetadata(node *yaml.Node) *SkillMetadata {
	if node == nil || node.Kind == 0 {
		return nil
	}
	// Marshal back to YAML then decode as JSON-like structure
	yamlBytes, err := yaml.Marshal(node)
	if err != nil {
		return nil
	}

	// Unmarshal YAML into a generic map, then marshal to JSON, then unmarshal to struct
	var raw interface{}
	if err := yaml.Unmarshal(yamlBytes, &raw); err != nil {
		return nil
	}

	jsonBytes, err := json.Marshal(convertYAMLToJSON(raw))
	if err != nil {
		return nil
	}

	var meta SkillMetadata
	if err := json.Unmarshal(jsonBytes, &meta); err != nil {
		return nil
	}
	return &meta
}

// convertYAMLToJSON converts YAML map[string]interface{} (which uses map[interface{}]interface{})
// to JSON-compatible map[string]interface{}.
func convertYAMLToJSON(v interface{}) interface{} {
	switch val := v.(type) {
	case map[string]interface{}:
		result := make(map[string]interface{}, len(val))
		for k, v := range val {
			result[k] = convertYAMLToJSON(v)
		}
		return result
	case map[interface{}]interface{}:
		result := make(map[string]interface{}, len(val))
		for k, v := range val {
			result[fmt.Sprint(k)] = convertYAMLToJSON(v)
		}
		return result
	case []interface{}:
		result := make([]interface{}, len(val))
		for i, v := range val {
			result[i] = convertYAMLToJSON(v)
		}
		return result
	default:
		return v
	}
}

// checkGating validates whether a skill's requirements are met.
// Returns (gated, reason). gated=true means the skill should be skipped.
func checkGating(meta *SkillMetadata) (bool, string) {
	if meta == nil || meta.Meta() == nil {
		return false, ""
	}
	oc := meta.Meta()

	if oc.Always {
		return false, ""
	}

	// Check OS requirement
	if len(oc.OS) > 0 {
		currentOS := runtime.GOOS
		found := false
		for _, os := range oc.OS {
			if os == currentOS {
				found = true
				break
			}
		}
		if !found {
			return true, fmt.Sprintf("requires OS %v, current is %s", oc.OS, currentOS)
		}
	}

	if oc.Requires == nil {
		return false, ""
	}

	// Check required binaries
	for _, bin := range oc.Requires.Bins {
		if _, err := exec.LookPath(bin); err != nil {
			return true, fmt.Sprintf("required binary %q not found on PATH", bin)
		}
	}

	// Check anyBins (at least one must exist)
	if len(oc.Requires.AnyBins) > 0 {
		found := false
		for _, bin := range oc.Requires.AnyBins {
			if _, err := exec.LookPath(bin); err == nil {
				found = true
				break
			}
		}
		if !found {
			return true, fmt.Sprintf("none of required binaries %v found on PATH", oc.Requires.AnyBins)
		}
	}

	// Check required env vars
	for _, envVar := range oc.Requires.Env {
		if os.Getenv(envVar) == "" {
			return true, fmt.Sprintf("required env var %q not set", envVar)
		}
	}

	return false, ""
}

// fastclawBaseDir returns the shared FastClaw root. Used as the parent for
// skills/, users/<uid>/skills/, etc.
func fastclawBaseDir() string {
	home, err := config.WorkspaceRootDir()
	if err != nil {
		return ""
	}
	return home
}

// fastclawManagedDir returns the FastClaw managed global skills directory.
func fastclawManagedDir() string {
	base := fastclawBaseDir()
	if base == "" {
		return ""
	}
	return filepath.Join(base, "skills")
}

func expandPath(path string) string {
	if strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return path
		}
		return filepath.Join(home, path[2:])
	}
	return path
}

func firstLine(s string) string {
	if idx := strings.IndexByte(s, '\n'); idx >= 0 {
		return s[:idx]
	}
	if len(s) > 120 {
		return s[:120] + "..."
	}
	return s
}

// FindSkillForPath returns the skill name if the given path is within a skill directory.
func FindSkillForPath(path string, skillDirs []string) string {
	absPath, err := filepath.Abs(path)
	if err != nil {
		return ""
	}
	for _, dir := range skillDirs {
		absDir, err := filepath.Abs(dir)
		if err != nil {
			continue
		}
		if strings.HasPrefix(absPath, absDir+string(filepath.Separator)) {
			// Extract skill name (first component after the skills dir)
			rel, err := filepath.Rel(absDir, absPath)
			if err != nil {
				continue
			}
			parts := strings.SplitN(rel, string(filepath.Separator), 2)
			if len(parts) > 0 {
				return parts[0]
			}
		}
	}
	return ""
}
