package shutdown

import "sync/atomic"

// State is shared by HTTP, gateway workers, and queue shutdown logic.
// Closing starts with Drain(), which makes readiness fail and stops new work.
type State struct {
	draining atomic.Bool
}

func NewState() *State {
	return &State{}
}

func (s *State) StartDrain() {
	if s == nil {
		return
	}
	s.draining.Store(true)
}

func (s *State) IsDraining() bool {
	return s != nil && s.draining.Load()
}
