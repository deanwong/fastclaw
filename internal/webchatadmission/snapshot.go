package webchatadmission

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"time"
)

type Snapshot struct {
	Enabled              bool        `json:"enabled"`
	VMRunning            int         `json:"vmRunning"`
	VMRunningMax         int         `json:"vmRunningMax"`
	VMQueued             int         `json:"vmQueued"`
	VMQueuedMax          int         `json:"vmQueuedMax"`
	OldestQueuedMs       int64       `json:"oldestQueuedMs"`
	AdmittedTotal        uint64      `json:"admittedTotal"`
	QueuedTotal          uint64      `json:"queuedTotal"`
	RejectedTotal        uint64      `json:"rejectedTotal"`
	QueueTimeoutTotal    uint64      `json:"queueTimeoutTotal"`
	QueueCancelledTotal  uint64      `json:"queueCancelledTotal"`
	ReleasedTotal        uint64      `json:"releasedTotal"`
	UserRunningMaxPerVM  int         `json:"userRunningMaxPerVM"`
	UserQueuedMaxPerVM   int         `json:"userQueuedMaxPerVM"`
	AgentRunningMaxPerVM int         `json:"agentRunningMaxPerVM"`
	AgentQueuedMaxPerVM  int         `json:"agentQueuedMaxPerVM"`
	TopUsers             []ScopeLoad `json:"topUsers"`
	TopAgents            []ScopeLoad `json:"topAgents"`
}

type ScopeLoad struct {
	Key     string `json:"key"`
	Running int    `json:"running"`
	Queued  int    `json:"queued"`
}

func (c *Local) Snapshot() Snapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	oldestMs := int64(0)
	if len(c.queued) > 0 {
		oldestMs = time.Since(c.queued[0].enqueued).Milliseconds()
	}
	return Snapshot{
		Enabled:              c.limits.Enabled,
		VMRunning:            c.running,
		VMRunningMax:         c.limits.VMRunningMax,
		VMQueued:             len(c.queued),
		VMQueuedMax:          c.limits.VMQueuedMax,
		OldestQueuedMs:       oldestMs,
		AdmittedTotal:        c.totals.admitted,
		QueuedTotal:          c.totals.queued,
		RejectedTotal:        c.totals.rejected,
		QueueTimeoutTotal:    c.totals.queueTimeout,
		QueueCancelledTotal:  c.totals.queueCancelled,
		ReleasedTotal:        c.totals.released,
		UserRunningMaxPerVM:  c.limits.UserRunningMaxPerVM,
		UserQueuedMaxPerVM:   c.limits.UserQueuedMaxPerVM,
		AgentRunningMaxPerVM: c.limits.AgentRunningMaxPerVM,
		AgentQueuedMaxPerVM:  c.limits.AgentQueuedMaxPerVM,
		TopUsers:             topScopeLoads(c.runUsers, c.qUsers, true),
		TopAgents:            topScopeLoads(c.runAgents, c.qAgents, false),
	}
}

func topScopeLoads(running, queued map[string]int, hashKey bool) []ScopeLoad {
	keys := make(map[string]struct{}, len(running)+len(queued))
	for key := range running {
		keys[key] = struct{}{}
	}
	for key := range queued {
		keys[key] = struct{}{}
	}
	out := make([]ScopeLoad, 0, len(keys))
	for key := range keys {
		display := key
		if hashKey {
			display = shortHash(key)
		}
		out = append(out, ScopeLoad{Key: display, Running: running[key], Queued: queued[key]})
	}
	sort.Slice(out, func(i, j int) bool {
		left := out[i].Running + out[i].Queued
		right := out[j].Running + out[j].Queued
		if left == right {
			return out[i].Key < out[j].Key
		}
		return left > right
	})
	if len(out) > 10 {
		out = out[:10]
	}
	return out
}

func shortHash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])[:12]
}
