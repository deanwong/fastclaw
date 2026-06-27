package sandbox

import (
	"context"

	workspace2 "github.com/fastclaw-ai/fastclaw/internal/workspace"
)

func (m *dockerRuntimeManager) isDirectRuntimeView(ctx context.Context, view workspace2.ViewRef) bool {
	backend, err := m.workspaceBackend()
	if err != nil {
		return false
	}
	runtimeView, err := backend.RuntimeView(ctx, view)
	return err == nil && runtimeView.Mode == workspace2.RuntimeViewDirect
}

func (m *dockerRuntimeManager) usesDirectRuntimeViews(ctx context.Context) bool {
	backend, err := m.workspaceBackend()
	if err != nil {
		return false
	}
	if backend.BackendName() == "directfs" {
		return true
	}
	runtimeView, err := backend.RuntimeView(ctx, workspace2.ViewRef{Kind: workspace2.ViewKindAgentTree, AgentID: "__runtime_gc_probe__"})
	return err == nil && runtimeView.Mode == workspace2.RuntimeViewDirect
}

func (m *dockerRuntimeManager) runtimeWorkdir(ctx context.Context, view workspace2.ViewRef) (string, error) {
	backend, err := m.workspaceBackend()
	if err != nil {
		return "", err
	}
	runtimeView, err := backend.RuntimeView(ctx, view)
	if err != nil {
		return "", err
	}
	return runtimeView.Workdir, nil
}
