package webchatadmission

import (
	"context"
	"sync"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/config"
)

const (
	DecisionAdmitted = "admitted"
	DecisionQueued   = "queued"
	DecisionRejected = "rejected"

	ReasonDisabled         = "disabled"
	ReasonAdmitted         = "admitted"
	ReasonVMRunningFull    = "vm_running_full"
	ReasonUserRunningFull  = "user_running_full"
	ReasonAgentRunningFull = "agent_running_full"
	ReasonQueueFull        = "vm_queue_full"
	ReasonUserQueueFull    = "user_queue_full"
	ReasonAgentQueueFull   = "agent_queue_full"
)

type Request struct {
	UserID    string
	AgentID   string
	SessionID string
}

type Limits struct {
	Enabled              bool          `json:"enabled"`
	VMRunningMax         int           `json:"vmRunningMax"`
	VMQueuedMax          int           `json:"vmQueuedMax"`
	UserRunningMaxPerVM  int           `json:"userRunningMaxPerVM"`
	UserQueuedMaxPerVM   int           `json:"userQueuedMaxPerVM"`
	AgentRunningMaxPerVM int           `json:"agentRunningMaxPerVM"`
	AgentQueuedMaxPerVM  int           `json:"agentQueuedMaxPerVM"`
	QueueWaitTimeout     time.Duration `json:"-"`
	QueueStatusInterval  time.Duration `json:"-"`
	QueueWaitTimeoutSec  int           `json:"queueWaitTimeoutSec"`
	QueueStatusSec       int           `json:"queueStatusIntervalSec"`
}

type QueueState struct {
	Decision             string `json:"decision"`
	Reason               string `json:"reason,omitempty"`
	Position             int    `json:"position,omitempty"`
	VMRunning            int    `json:"vmRunning"`
	VMQueued             int    `json:"vmQueued"`
	UserRunning          int    `json:"userRunning"`
	UserQueued           int    `json:"userQueued"`
	AgentRunning         int    `json:"agentRunning"`
	AgentQueued          int    `json:"agentQueued"`
	VMRunningMax         int    `json:"vmRunningMax"`
	VMQueuedMax          int    `json:"vmQueuedMax"`
	UserRunningMaxPerVM  int    `json:"userRunningMaxPerVM"`
	UserQueuedMaxPerVM   int    `json:"userQueuedMaxPerVM"`
	AgentRunningMaxPerVM int    `json:"agentRunningMaxPerVM"`
	AgentQueuedMaxPerVM  int    `json:"agentQueuedMaxPerVM"`
	WaitMs               int64  `json:"waitMs,omitempty"`
}

type Lease struct {
	c    *Local
	req  Request
	once sync.Once
}

func (l *Lease) Release() {
	if l == nil || l.c == nil {
		return
	}
	l.once.Do(func() {
		l.c.release(l.req)
	})
}

type Local struct {
	mu        sync.Mutex
	limits    Limits
	running   int
	queued    []*waiter
	runUsers  map[string]int
	runAgents map[string]int
	qUsers    map[string]int
	qAgents   map[string]int
	totals    counters
}

type waiter struct {
	req      Request
	enqueued time.Time
	granted  chan *Lease
	canceled bool
}

type counters struct {
	admitted       uint64
	queued         uint64
	rejected       uint64
	queueTimeout   uint64
	queueCancelled uint64
	released       uint64
}

func NewLocal(cfg config.WebChatAdmissionCfg) *Local {
	return &Local{
		limits:    Normalize(cfg),
		runUsers:  make(map[string]int),
		runAgents: make(map[string]int),
		qUsers:    make(map[string]int),
		qAgents:   make(map[string]int),
	}
}

func Normalize(cfg config.WebChatAdmissionCfg) Limits {
	enabled := true
	if cfg.Enabled != nil {
		enabled = *cfg.Enabled
	}
	out := Limits{
		Enabled:              enabled,
		VMRunningMax:         withDefault(cfg.VMRunningMax, 50),
		VMQueuedMax:          withDefault(cfg.VMQueuedMax, 200),
		UserRunningMaxPerVM:  withDefault(cfg.UserRunningMaxPerVM, 3),
		UserQueuedMaxPerVM:   withDefault(cfg.UserQueuedMaxPerVM, 5),
		AgentRunningMaxPerVM: withDefault(cfg.AgentRunningMaxPerVM, 50),
		AgentQueuedMaxPerVM:  withDefault(cfg.AgentQueuedMaxPerVM, 100),
		QueueWaitTimeout:     time.Duration(withDefault(cfg.QueueWaitTimeoutSec, 120)) * time.Second,
		QueueStatusInterval:  time.Duration(withDefault(cfg.QueueStatusIntervalSec, 5)) * time.Second,
		QueueWaitTimeoutSec:  withDefault(cfg.QueueWaitTimeoutSec, 120),
		QueueStatusSec:       withDefault(cfg.QueueStatusIntervalSec, 5),
	}
	return out
}

func withDefault(value, fallback int) int {
	if value <= 0 {
		return fallback
	}
	return value
}

func (c *Local) Limits() Limits {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.limits
}

func (c *Local) Update(cfg config.WebChatAdmissionCfg) Limits {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.limits = Normalize(cfg)
	c.drainQueueLocked()
	return c.limits
}

func (c *Local) TryAcquire(req Request) (*Lease, QueueState, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.limits.Enabled {
		c.totals.admitted++
		return &Lease{}, c.stateLocked(req, nil, DecisionAdmitted, ReasonDisabled), true
	}
	c.drainQueueLocked()
	if c.canRunLocked(req) {
		lease := c.grantLocked(req)
		return lease, c.stateLocked(req, nil, DecisionAdmitted, ReasonAdmitted), true
	}
	reason := c.runRejectReasonLocked(req)
	c.totals.rejected++
	return nil, c.stateLocked(req, nil, DecisionRejected, reason), false
}

func (c *Local) Acquire(ctx context.Context, req Request, onUpdate func(QueueState)) (*Lease, string, error) {
	c.mu.Lock()
	if !c.limits.Enabled {
		c.totals.admitted++
		c.mu.Unlock()
		return &Lease{}, DecisionAdmitted, nil
	}
	c.drainQueueLocked()
	if c.canRunLocked(req) {
		lease := c.grantLocked(req)
		state := c.stateLocked(req, nil, DecisionAdmitted, ReasonAdmitted)
		c.mu.Unlock()
		if onUpdate != nil {
			onUpdate(state)
		}
		return lease, DecisionAdmitted, nil
	}
	if reason := c.queueRejectReasonLocked(req); reason != "" {
		c.totals.rejected++
		state := c.stateLocked(req, nil, DecisionRejected, reason)
		c.mu.Unlock()
		if onUpdate != nil {
			onUpdate(state)
		}
		return nil, DecisionRejected, nil
	}
	w := &waiter{req: req, enqueued: time.Now(), granted: make(chan *Lease, 1)}
	c.queued = append(c.queued, w)
	c.qUsers[req.UserID]++
	c.qAgents[req.AgentID]++
	c.totals.queued++
	state := c.stateLocked(req, w, DecisionQueued, "")
	interval := c.limits.QueueStatusInterval
	c.mu.Unlock()
	if onUpdate != nil {
		onUpdate(state)
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case lease := <-w.granted:
			return lease, DecisionQueued, nil
		case <-ticker.C:
			if onUpdate != nil {
				onUpdate(c.QueueState(w))
			}
		case <-ctx.Done():
			if lease := c.cancelWaiter(w, ctx.Err()); lease != nil {
				lease.Release()
			}
			return nil, DecisionQueued, ctx.Err()
		}
	}
}

func (c *Local) QueueState(w *waiter) QueueState {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stateLocked(w.req, w, DecisionQueued, "")
}

func (c *Local) canRunLocked(req Request) bool {
	if !c.limits.Enabled {
		return true
	}
	return c.runRejectReasonLocked(req) == ""
}

func (c *Local) runRejectReasonLocked(req Request) string {
	if c.running >= c.limits.VMRunningMax {
		return ReasonVMRunningFull
	}
	if c.runUsers[req.UserID] >= c.limits.UserRunningMaxPerVM {
		return ReasonUserRunningFull
	}
	if c.runAgents[req.AgentID] >= c.limits.AgentRunningMaxPerVM {
		return ReasonAgentRunningFull
	}
	return ""
}

func (c *Local) queueRejectReasonLocked(req Request) string {
	if len(c.queued) >= c.limits.VMQueuedMax {
		return ReasonQueueFull
	}
	if c.qUsers[req.UserID] >= c.limits.UserQueuedMaxPerVM {
		return ReasonUserQueueFull
	}
	if c.qAgents[req.AgentID] >= c.limits.AgentQueuedMaxPerVM {
		return ReasonAgentQueueFull
	}
	return ""
}

func (c *Local) grantLocked(req Request) *Lease {
	c.running++
	c.runUsers[req.UserID]++
	c.runAgents[req.AgentID]++
	c.totals.admitted++
	return &Lease{c: c, req: req}
}

func (c *Local) release(req Request) {
	c.mu.Lock()
	defer c.mu.Unlock()
	decMap(c.runUsers, req.UserID)
	decMap(c.runAgents, req.AgentID)
	if c.running > 0 {
		c.running--
	}
	c.totals.released++
	c.drainQueueLocked()
}

func (c *Local) drainQueueLocked() {
	for i := 0; i < len(c.queued); {
		w := c.queued[i]
		if w.canceled {
			c.queued = append(c.queued[:i], c.queued[i+1:]...)
			continue
		}
		if !c.canRunLocked(w.req) {
			i++
			continue
		}
		c.queued = append(c.queued[:i], c.queued[i+1:]...)
		decMap(c.qUsers, w.req.UserID)
		decMap(c.qAgents, w.req.AgentID)
		w.granted <- c.grantLocked(w.req)
	}
}

func (c *Local) cancelWaiter(w *waiter, err error) *Lease {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, queued := range c.queued {
		if queued != w {
			continue
		}
		c.queued = append(c.queued[:i], c.queued[i+1:]...)
		decMap(c.qUsers, w.req.UserID)
		decMap(c.qAgents, w.req.AgentID)
		w.canceled = true
		if err == context.DeadlineExceeded {
			c.totals.queueTimeout++
		} else {
			c.totals.queueCancelled++
		}
		return nil
	}
	select {
	case lease := <-w.granted:
		return lease
	default:
		return nil
	}
}

func decMap(values map[string]int, key string) {
	if values[key] <= 1 {
		delete(values, key)
		return
	}
	values[key]--
}

func (c *Local) stateLocked(req Request, w *waiter, decision, reason string) QueueState {
	position := 0
	waitMs := int64(0)
	if w != nil {
		waitMs = time.Since(w.enqueued).Milliseconds()
		for i, queued := range c.queued {
			if queued == w {
				position = i + 1
				break
			}
		}
	}
	return QueueState{
		Decision:             decision,
		Reason:               reason,
		Position:             position,
		VMRunning:            c.running,
		VMQueued:             len(c.queued),
		UserRunning:          c.runUsers[req.UserID],
		UserQueued:           c.qUsers[req.UserID],
		AgentRunning:         c.runAgents[req.AgentID],
		AgentQueued:          c.qAgents[req.AgentID],
		VMRunningMax:         c.limits.VMRunningMax,
		VMQueuedMax:          c.limits.VMQueuedMax,
		UserRunningMaxPerVM:  c.limits.UserRunningMaxPerVM,
		UserQueuedMaxPerVM:   c.limits.UserQueuedMaxPerVM,
		AgentRunningMaxPerVM: c.limits.AgentRunningMaxPerVM,
		AgentQueuedMaxPerVM:  c.limits.AgentQueuedMaxPerVM,
		WaitMs:               waitMs,
	}
}
