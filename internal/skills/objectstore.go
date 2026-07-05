package skills

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/fastclaw-ai/fastclaw/internal/workspace"
)

// Skill bundles are static file trees that need to live on the local disk
// for SkillsLoader to discover them, but in multi-pod deployments the
// disk is pod-local. To make installs consistent across replicas we mirror
// every installed skill into the shared workspace store and hydrate it back
// onto each pod's disk on startup / reload.
//
// Key layout under the workspace store:
//
//	<owner>/skills/<skillName>/<relFile>
//
// Owner is the agent ID for per-agent skills, or GlobalSkillOwner for the
// platform-wide directory (`~/.fastclaw/skills/`).
const (
	// GlobalSkillOwner is the synthetic "agent ID" used as the prefix for
	// globally-installed skills in the workspace store. A real agent can
	// never collide with it because agent names are validated to be lower
	// alphanumeric + hyphens (see setup/handlers_agents.go:agentNameRE),
	// so the leading underscore keeps this namespace separate.
	GlobalSkillOwner = "_global"

	// userSkillOwnerPrefix is the leading marker for per-user pseudo
	// owner keys (`_user_<uid>`). Same leading-underscore convention as
	// GlobalSkillOwner so it can never collide with a real agent ID.
	userSkillOwnerPrefix = "_user_"
)

// UserSkillOwner returns the workspace.Store pseudo-owner key for a
// chatter's per-user skills. Empty userID returns "" so callers can
// short-circuit on legacy / single-user installs.
func UserSkillOwner(userID string) string {
	if userID == "" {
		return ""
	}
	return userSkillOwnerPrefix + userID
}

// packSkillOwnerPrefix is the leading marker for skill-pack pseudo owner
// keys (`_pack_<id>`). Same leading-underscore convention as
// GlobalSkillOwner / userSkillOwnerPrefix so it can never collide with a
// real agent ID (validated lower-alnum + hyphens).
const packSkillOwnerPrefix = "_pack_"

// PackSkillOwner returns the workspace.Store owner key for a skill pack.
// The pack id "global" is the reserved default pack: it maps to the
// existing GlobalSkillOwner (`_global`) so the pack system layers on top
// of today's global skills with zero data migration. Every other id gets
// its own `_pack_<id>` namespace. Empty id returns "" so callers can
// short-circuit.
func PackSkillOwner(id string) string {
	if id == "" {
		return ""
	}
	if id == "global" {
		return GlobalSkillOwner
	}
	return packSkillOwnerPrefix + id
}

// SyncSkillUp publishes <rootDir>/<skillName>/ as one archive bundle plus one
// generated manifest. The name is kept for compatibility with older callers.
func SyncSkillUp(ctx context.Context, ws workspace.Store, owner, skillName, rootDir string) error {
	if ws == nil {
		return nil
	}
	_, err := PublishSkillBundle(ctx, ws, owner, skillName, rootDir, BundleSource{Type: "sync"})
	return err
}

// MirrorSkillsUp uploads any local skill subdir under rootDir whose name
// is absent from the workspace store under owner. Pairs with
// HydrateSkillsDown: hydrate-down brings remote→local at LoadSkills
// entry, mirror-up catches anything the agent just wrote locally
// (typically `npx skills add -g -y` into the per-user bind-mount) and
// pushes it so sibling pods see it on their next hydrate cycle.
//
// Skip-criterion is "skill name absent from remote", not per-file diff,
// so a skill that already exists on remote is treated as authoritative-
// remote (no re-upload, no overwrite). Half-installed dirs without
// SKILL.md are skipped to avoid uploading partial state mid-install.
func MirrorSkillsUp(ctx context.Context, ws workspace.Store, owner, rootDir string) error {
	if ws == nil || owner == "" {
		return nil
	}
	objs, err := ws.List(ctx, owner, "", "")
	if err != nil {
		return fmt.Errorf("list workspace skills for %s: %w", owner, err)
	}
	remoteSkills := make(map[string]bool)
	for _, o := range objs {
		p := filepath.ToSlash(o.Path)
		if !strings.HasPrefix(p, skillBundlesKeyPrefix+"/") || !strings.HasSuffix(p, "/manifest.json") {
			continue
		}
		rest := strings.TrimPrefix(p, skillBundlesKeyPrefix+"/")
		name := strings.TrimSuffix(rest, "/manifest.json")
		if name != "" && !strings.Contains(name, "/") {
			remoteSkills[name] = true
		}
	}
	entries, err := os.ReadDir(rootDir)
	if err != nil {
		// Missing local dir == nothing to mirror; not an error.
		return nil
	}
	uploaded := 0
	for _, e := range entries {
		if !e.IsDir() || remoteSkills[e.Name()] {
			continue
		}
		// Only upload dirs that look fully installed. Without this guard
		// a concurrent npx install could push a half-written tree.
		if _, statErr := os.Stat(filepath.Join(rootDir, e.Name(), "SKILL.md")); statErr != nil {
			continue
		}
		if upErr := SyncSkillUp(ctx, ws, owner, e.Name(), rootDir); upErr != nil {
			slog.Warn("mirror skill up failed", "owner", owner, "skill", e.Name(), "error", upErr)
			continue
		}
		uploaded++
	}
	if uploaded > 0 {
		slog.Info("mirrored new local skills to workspace store", "owner", owner, "count", uploaded)
	}
	return nil
}

// DeleteSkillUp removes the published archive and manifest for a skill.
// Missing keys are tolerated. The name is kept for compatibility.
func DeleteSkillUp(ctx context.Context, ws workspace.Store, owner, skillName string) error {
	return DeleteSkillBundle(ctx, ws, owner, skillName)
}

// HydrateSkillsDown mirrors published skill bundles into <rootDir>/ so
// SkillsLoader sees the same set of skills the workspace store has.
func HydrateSkillsDown(ctx context.Context, ws workspace.Store, owner, rootDir string, keepLocal ...string) error {
	return HydrateSkillBundles(ctx, ws, owner, rootDir, keepLocal...)
}

// ListRemoteSkillNames returns the unique skill folder names present in
// the workspace store. Used so the admin UI can show all skills the agent owns
// even if this pod hasn't hydrated them yet.
func ListRemoteSkillNames(ctx context.Context, ws workspace.Store, owner string) ([]string, error) {
	return ListRemoteSkillBundles(ctx, ws, owner)
}
