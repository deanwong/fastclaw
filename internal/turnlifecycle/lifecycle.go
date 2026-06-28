package turnlifecycle

import (
	"context"
	"encoding/json"
	"os"
	"strconv"
	"sync"
	"time"
)

// Event is a cross-node lifecycle notification for one turn.
type Event struct {
	UserID    string    `json:"userId,omitempty"`
	TurnID    string    `json:"turnId"`
	Type      string    `json:"type,omitempty"`
	Reason    string    `json:"reason,omitempty"`
	Source    string    `json:"source,omitempty"`
	At        time.Time `json:"at"`
	SessionID string    `json:"sessionId,omitempty"`
	AgentID   string    `json:"agentId,omitempty"`
}

const EventTypeStopRequested = "stop_requested"

// TurnKey composes the stable identity used to locate one in-flight
// turn on the local node.
func TurnKey(userID, agentID, sessionID string) string { return Key(userID, agentID, sessionID) }

// Key composes the identity used to locate one in-flight turn.
func Key(userID, agentID, sessionID string) string {
	return userID + "/" + agentID + "/" + sessionID
}

func Encode(ev Event) ([]byte, error) {
	if ev.At.IsZero() {
		ev.At = time.Now().UTC()
	}
	if ev.Type == "" {
		ev.Type = EventTypeStopRequested
	}
	return json.Marshal(ev)
}

func Decode(data []byte) (Event, error) {
	var ev Event
	if err := json.Unmarshal(data, &ev); err != nil {
		return Event{}, err
	}
	if ev.Type == "" {
		ev.Type = EventTypeStopRequested
	}
	return ev, nil
}

var (
	holderOnce sync.Once
	holderID   string
)

// HolderID returns a process-stable identifier for lease ownership.
func HolderID() string {
	holderOnce.Do(func() {
		host, err := os.Hostname()
		if err != nil || host == "" {
			host = "unknown"
		}
		holderID = host + ":" + strconv.Itoa(os.Getpid())
	})
	return holderID
}

type syncSub struct {
	ch   chan Event
	once sync.Once
}

func NewSyncSubscription(buf int) *syncSub {
	if buf <= 0 {
		buf = 16
	}
	return &syncSub{ch: make(chan Event, buf)}
}

func (s *syncSub) C() <-chan Event { return s.ch }

func (s *syncSub) send(ev Event) {
	select {
	case s.ch <- ev:
	default:
	}
}

func (s *syncSub) Close() error {
	s.once.Do(func() {
		close(s.ch)
	})
	return nil
}

// Registry keeps a local lifecycle callback per in-flight turn.
type Registry interface {
	Register(key, turnID string, cancel func())
	Release(key, turnID string)
	Cancel(key, turnID string) bool
	Current(key string) (turnID string, ok bool)
}

type registryCtxKey struct{}

// WithRegistry attaches the local lifecycle registry to ctx so the agent loop
// can register its turn cancel function without threading an extra
// parameter through every agent entry point.
func WithRegistry(ctx context.Context, reg Registry) context.Context {
	if ctx == nil || reg == nil {
		return ctx
	}
	return context.WithValue(ctx, registryCtxKey{}, reg)
}

// RegistryFromContext returns the lifecycle registry attached by WithRegistry.
func RegistryFromContext(ctx context.Context) Registry {
	if ctx == nil {
		return nil
	}
	reg, _ := ctx.Value(registryCtxKey{}).(Registry)
	return reg
}

type localRegistry struct {
	mu   sync.Mutex
	turn map[string]*registryEntry
}

type registryEntry struct {
	turnID string
	cancel func()
	once   sync.Once
}

func NewRegistry() Registry {
	return &localRegistry{turn: make(map[string]*registryEntry)}
}

func (r *localRegistry) Register(key, turnID string, cancel func()) {
	if key == "" || cancel == nil {
		return
	}
	r.mu.Lock()
	r.turn[key] = &registryEntry{turnID: turnID, cancel: cancel}
	r.mu.Unlock()
}

func (r *localRegistry) Release(key, turnID string) {
	if key == "" {
		return
	}
	r.mu.Lock()
	if entry, ok := r.turn[key]; ok && (turnID == "" || entry.turnID == turnID) {
		delete(r.turn, key)
	}
	r.mu.Unlock()
}

func (r *localRegistry) Cancel(key, turnID string) bool {
	if key == "" {
		return false
	}
	r.mu.Lock()
	entry, ok := r.turn[key]
	r.mu.Unlock()
	if !ok || entry.cancel == nil {
		return false
	}
	if turnID != "" && entry.turnID != turnID {
		return false
	}
	entry.once.Do(entry.cancel)
	return true
}

func (r *localRegistry) Current(key string) (string, bool) {
	if key == "" {
		return "", false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	entry, ok := r.turn[key]
	if !ok {
		return "", false
	}
	return entry.turnID, true
}
