package tools

import (
	"context"

	"github.com/fastclaw-ai/fastclaw/internal/workspace"
)

func (r *Registry) usesWorkspaceSkillBundles() bool {
	return r != nil && r.workspaceStore != nil && !workspace.UsesSharedHomeSkills(r.workspaceStore)
}

func (r *Registry) skillDraftStore(ctx context.Context) (workspace.Store, string) {
	if !r.usesWorkspaceSkillBundles() {
		return nil, ""
	}
	return r.workspaceStore, r.skillStoreOwnerFor(ctx)
}
