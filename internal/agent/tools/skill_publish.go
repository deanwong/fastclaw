package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/fastclaw-ai/fastclaw/internal/skills"
)

func registerPublishSkill(r *Registry, agentSkillsDir string, onReload func()) {
	r.Register(
		"publish_skill",
		"Publish unpublished changes for a skill draft. Use this after editing files under skills/<name>/... when the user wants the modified skill to become active.",
		map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"name": map[string]interface{}{
					"type":        "string",
					"description": "Skill folder name under skills/.",
				},
				"scope": map[string]interface{}{
					"type":        "string",
					"enum":        []string{"user", "agent"},
					"description": "Where to publish the skill. Default is `user` when a user skill bucket is available.",
				},
			},
			"required": []string{"name"},
		},
		func(ctx context.Context, args json.RawMessage) (string, error) {
			var params struct {
				Name  string `json:"name"`
				Scope string `json:"scope"`
			}
			if err := json.Unmarshal(args, &params); err != nil {
				return "", err
			}
			params.Name = strings.TrimSpace(params.Name)
			if params.Name == "" {
				return "", fmt.Errorf("name is required")
			}
			if strings.ContainsAny(params.Name, `/\`) || params.Name == "." || params.Name == ".." {
				return "", fmt.Errorf("invalid skill name %q", params.Name)
			}
			target, err := r.skillInstallTarget(ctx, params.Scope, agentSkillsDir)
			if err != nil {
				return "", err
			}
			return r.publishSkillDraft(ctx, params.Name, target, onReload)
		},
	)
}

func (r *Registry) publishSkillDraft(ctx context.Context, name string, target skillInstallTarget, onReload func()) (string, error) {
	if !r.usesWorkspaceSkillBundles() {
		result, err := skills.PublishSkillDraftLocal(ctx, name, target.dir)
		if err != nil {
			return "", fmt.Errorf("publish local skill draft: %w", err)
		}
		if onReload != nil {
			onReload()
		}
		return fmt.Sprintf("Published skill %q to %s scope (%d files).", name, target.scope, result.FileCount), nil
	}
	manifest, err := skills.PublishSkillDraft(ctx, r.workspaceStore, target.owner, name, target.dir, skills.BundleSource{Type: "publish"})
	if err != nil {
		return "", fmt.Errorf("publish skill draft: %w", err)
	}
	if onReload != nil {
		onReload()
	}
	return fmt.Sprintf("Published skill %q to %s scope (%d files, %d bytes bundle).", name, target.scope, manifest.FileCount, manifest.BundleBytes), nil
}
