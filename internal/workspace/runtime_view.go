package workspace

import (
	"context"
	"time"
)

type RuntimeViewMode string

const (
	RuntimeViewMaterialized RuntimeViewMode = "materialized"
	RuntimeViewDirect       RuntimeViewMode = "direct"
)

type RuntimeView struct {
	View      ViewRef
	Root      string
	Workdir   string
	Revision  int64
	Watermark time.Time
	Mode      RuntimeViewMode
}

type WorkspaceBackend interface {
	Store

	RuntimeView(ctx context.Context, view ViewRef) (RuntimeView, error)
	CurrentViewRevision(ctx context.Context, agentID, projectID, sessionID string) (ViewRevision, error)
	BackendName() string
	Close() error
}

func runtimeViewWorkdir(view ViewRef) string {
	if view.Kind == ViewKindProjectTree && view.SessionID != "" {
		return view.SessionID
	}
	return ""
}
