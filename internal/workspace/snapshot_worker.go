package workspace

import (
	"context"
	"log/slog"
	"os"
	"strings"
	"sync"
)

type snapshotWorker struct {
	materializer *Materializer
	ch           chan ViewRef
	stop         chan struct{}
	done         chan struct{}
	closeOnce    sync.Once
	mu           sync.Mutex
	pending      map[ViewRef]bool
}

func newSnapshotWorker(materializer *Materializer) *snapshotWorker {
	if materializer == nil {
		return nil
	}
	w := &snapshotWorker{
		materializer: materializer,
		ch:           make(chan ViewRef, 128),
		stop:         make(chan struct{}),
		done:         make(chan struct{}),
		pending:      make(map[ViewRef]bool),
	}
	go w.loop()
	return w
}

func (w *snapshotWorker) Enqueue(view ViewRef) {
	if w == nil {
		return
	}
	w.mu.Lock()
	select {
	case <-w.stop:
		w.mu.Unlock()
		return
	default:
	}
	if w.pending[view] {
		w.mu.Unlock()
		return
	}
	w.pending[view] = true
	w.mu.Unlock()
	select {
	case w.ch <- view:
	case <-w.stop:
		w.clearPending(view)
	default:
		go w.enqueueWhenReady(view)
	}
}

func (w *snapshotWorker) loop() {
	defer close(w.done)
	for {
		var view ViewRef
		select {
		case <-w.stop:
			return
		case view = <-w.ch:
		}
		if _, _, err := w.materializer.Materialize(context.Background(), view); err != nil {
			slog.Warn("workspace snapshot rebuild failed",
				"view_kind", view.Kind,
				"agent", view.AgentID,
				"project", view.ProjectID,
				"session", view.SessionID,
				"error", err)
		} else if isMasterNode() {
			if err := w.materializer.pruneOldArtifacts(context.Background(), view, retainSnapshotsPerView); err != nil {
				slog.Warn("workspace snapshot prune failed",
					"view_kind", view.Kind,
					"agent", view.AgentID,
					"project", view.ProjectID,
					"session", view.SessionID,
					"error", err)
			}
		} else if strings.TrimSpace(os.Getenv(envFastclawMasterNode)) != "" {
			slog.Debug("workspace snapshot prune skipped on non-master node",
				"view_kind", view.Kind,
				"agent", view.AgentID,
				"project", view.ProjectID,
				"session", view.SessionID,
				"node_id", resolvedNodeID(),
				"master_node_id", strings.TrimSpace(os.Getenv(envFastclawMasterNode)))
		} else if err := w.materializer.pruneOldArtifacts(context.Background(), view, retainSnapshotsPerView); err != nil {
			slog.Warn("workspace snapshot prune failed",
				"view_kind", view.Kind,
				"agent", view.AgentID,
				"project", view.ProjectID,
				"session", view.SessionID,
				"error", err)
		}
		w.mu.Lock()
		delete(w.pending, view)
		w.mu.Unlock()
	}
}

func (w *snapshotWorker) Close() {
	if w == nil {
		return
	}
	w.closeOnce.Do(func() {
		close(w.stop)
	})
	<-w.done
}

func (w *snapshotWorker) enqueueWhenReady(view ViewRef) {
	select {
	case w.ch <- view:
	case <-w.stop:
		w.clearPending(view)
	}
}

func (w *snapshotWorker) clearPending(view ViewRef) {
	w.mu.Lock()
	delete(w.pending, view)
	w.mu.Unlock()
}

func affectedViewsForScope(scope ScopeRef) []ViewRef {
	views := []ViewRef{{Kind: ViewKindAgentTree, AgentID: scope.AgentID}}
	switch scope.Kind {
	case ScopeKindSession:
		views = append(views, ViewRef{Kind: ViewKindSession, AgentID: scope.AgentID, SessionID: scope.SessionID})
	case ScopeKindProjectRoot:
		views = append(views, ViewRef{Kind: ViewKindProjectTree, AgentID: scope.AgentID, ProjectID: scope.ProjectID})
	case ScopeKindProjectSession:
		views = append(views,
			ViewRef{Kind: ViewKindProjectTree, AgentID: scope.AgentID, ProjectID: scope.ProjectID},
			ViewRef{Kind: ViewKindProjectTree, AgentID: scope.AgentID, ProjectID: scope.ProjectID, SessionID: scope.SessionID},
		)
	}
	return uniqueViews(views)
}

func uniqueViews(in []ViewRef) []ViewRef {
	seen := make(map[ViewRef]bool, len(in))
	out := make([]ViewRef, 0, len(in))
	for _, view := range in {
		if seen[view] {
			continue
		}
		seen[view] = true
		out = append(out, view)
	}
	return out
}
