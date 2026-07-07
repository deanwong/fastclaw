package webchatadmission

import (
	"context"
	"testing"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/config"
)

func TestLocalAdmissionQueuesUntilRelease(t *testing.T) {
	enabled := true
	ctrl := NewLocal(config.WebChatAdmissionCfg{
		Enabled:                &enabled,
		VMRunningMax:           1,
		VMQueuedMax:            2,
		UserRunningMaxPerVM:    2,
		UserQueuedMaxPerVM:     2,
		QueueStatusIntervalSec: 1,
	})
	first := Request{UserID: "u-1", AgentID: "agent", SessionID: "s-1"}
	lease, decision, err := ctrl.Acquire(context.Background(), first, nil)
	if err != nil {
		t.Fatalf("Acquire first: %v", err)
	}
	if decision != DecisionAdmitted || lease == nil {
		t.Fatalf("first decision = %q lease nil=%v", decision, lease == nil)
	}

	second := Request{UserID: "u-1", AgentID: "agent", SessionID: "s-2"}
	acquired := make(chan *Lease, 1)
	go func() {
		lease, _, err := ctrl.Acquire(context.Background(), second, nil)
		if err != nil {
			t.Errorf("Acquire second: %v", err)
			return
		}
		acquired <- lease
	}()
	waitForSnapshot(t, ctrl, func(s Snapshot) bool { return s.VMQueued == 1 })
	lease.Release()

	select {
	case secondLease := <-acquired:
		if secondLease == nil {
			t.Fatal("second lease is nil")
		}
		secondLease.Release()
	case <-time.After(2 * time.Second):
		t.Fatal("queued acquire was not granted after release")
	}
	if snap := ctrl.Snapshot(); snap.VMRunning != 0 || snap.VMQueued != 0 {
		t.Fatalf("snapshot after releases = %+v", snap)
	}
}

func TestLocalAdmissionRejectsWhenQueueFull(t *testing.T) {
	enabled := true
	ctrl := NewLocal(config.WebChatAdmissionCfg{
		Enabled:             &enabled,
		VMRunningMax:        1,
		VMQueuedMax:         1,
		UserRunningMaxPerVM: 2,
		UserQueuedMaxPerVM:  2,
	})
	lease, _, err := ctrl.Acquire(context.Background(), Request{UserID: "u-1", AgentID: "agent", SessionID: "s-1"}, nil)
	if err != nil {
		t.Fatalf("Acquire running: %v", err)
	}
	defer lease.Release()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		_, _, _ = ctrl.Acquire(ctx, Request{UserID: "u-1", AgentID: "agent", SessionID: "s-2"}, nil)
	}()
	waitForSnapshot(t, ctrl, func(s Snapshot) bool { return s.VMQueued == 1 })

	var got QueueState
	lease, decision, err := ctrl.Acquire(context.Background(), Request{UserID: "u-1", AgentID: "agent", SessionID: "s-3"}, func(state QueueState) {
		got = state
	})
	if err != nil {
		t.Fatalf("Acquire rejected: %v", err)
	}
	if lease != nil || decision != DecisionRejected || got.Reason != ReasonQueueFull {
		t.Fatalf("rejected = lease:%v decision:%q state:%+v", lease, decision, got)
	}
}

func TestLocalAdmissionTryAcquireRejectsWithoutQueueing(t *testing.T) {
	enabled := true
	ctrl := NewLocal(config.WebChatAdmissionCfg{
		Enabled:             &enabled,
		VMRunningMax:        1,
		VMQueuedMax:         2,
		UserRunningMaxPerVM: 2,
		UserQueuedMaxPerVM:  2,
	})
	lease, _, err := ctrl.Acquire(context.Background(), Request{UserID: "u-1", AgentID: "agent", SessionID: "s-1"}, nil)
	if err != nil {
		t.Fatalf("Acquire running: %v", err)
	}
	defer lease.Release()

	gotLease, state, ok := ctrl.TryAcquire(Request{UserID: "u-2", AgentID: "agent", SessionID: "s-2"})
	if ok || gotLease != nil {
		t.Fatalf("TryAcquire = ok:%v lease:%v, want rejected nil lease", ok, gotLease)
	}
	if state.Reason != ReasonVMRunningFull {
		t.Fatalf("reason = %q, want %q", state.Reason, ReasonVMRunningFull)
	}
	if snap := ctrl.Snapshot(); snap.VMQueued != 0 || snap.RejectedTotal != 1 {
		t.Fatalf("snapshot = %+v", snap)
	}
}

func TestLocalAdmissionSkipsBlockedQueueHead(t *testing.T) {
	enabled := true
	ctrl := NewLocal(config.WebChatAdmissionCfg{
		Enabled:              &enabled,
		VMRunningMax:         2,
		VMQueuedMax:          4,
		UserRunningMaxPerVM:  1,
		UserQueuedMaxPerVM:   4,
		AgentRunningMaxPerVM: 4,
		AgentQueuedMaxPerVM:  4,
	})
	leaseA, _, err := ctrl.Acquire(context.Background(), Request{UserID: "u-a", AgentID: "agent", SessionID: "a-running"}, nil)
	if err != nil {
		t.Fatalf("Acquire A: %v", err)
	}
	leaseC, _, err := ctrl.Acquire(context.Background(), Request{UserID: "u-c", AgentID: "agent", SessionID: "c-running"}, nil)
	if err != nil {
		t.Fatalf("Acquire C: %v", err)
	}
	defer leaseA.Release()

	headGranted := make(chan struct{}, 1)
	go func() {
		lease, _, err := ctrl.Acquire(context.Background(), Request{UserID: "u-a", AgentID: "agent", SessionID: "a-queued"}, nil)
		if err != nil {
			t.Errorf("Acquire blocked head: %v", err)
			return
		}
		lease.Release()
		headGranted <- struct{}{}
	}()
	waitForSnapshot(t, ctrl, func(s Snapshot) bool { return s.VMQueued == 1 })

	tailGranted := make(chan *Lease, 1)
	go func() {
		lease, _, err := ctrl.Acquire(context.Background(), Request{UserID: "u-b", AgentID: "agent", SessionID: "b-queued"}, nil)
		if err != nil {
			t.Errorf("Acquire tail: %v", err)
			return
		}
		tailGranted <- lease
	}()
	waitForSnapshot(t, ctrl, func(s Snapshot) bool { return s.VMQueued == 2 })
	leaseC.Release()

	select {
	case tailLease := <-tailGranted:
		tailLease.Release()
	case <-headGranted:
		t.Fatal("blocked queue head was granted before eligible tail")
	case <-time.After(2 * time.Second):
		t.Fatal("eligible tail was not granted")
	}
}

func TestLocalAdmissionDoesNotIdleWhenQueueHeadBlocked(t *testing.T) {
	enabled := true
	ctrl := NewLocal(config.WebChatAdmissionCfg{
		Enabled:              &enabled,
		VMRunningMax:         2,
		VMQueuedMax:          4,
		UserRunningMaxPerVM:  1,
		UserQueuedMaxPerVM:   4,
		AgentRunningMaxPerVM: 4,
		AgentQueuedMaxPerVM:  4,
	})
	leaseA, _, err := ctrl.Acquire(context.Background(), Request{UserID: "u-a", AgentID: "agent", SessionID: "a-running"}, nil)
	if err != nil {
		t.Fatalf("Acquire A: %v", err)
	}
	defer leaseA.Release()

	headGranted := make(chan struct{}, 1)
	go func() {
		lease, _, err := ctrl.Acquire(context.Background(), Request{UserID: "u-a", AgentID: "agent", SessionID: "a-queued"}, nil)
		if err != nil {
			t.Errorf("Acquire blocked head: %v", err)
			return
		}
		lease.Release()
		headGranted <- struct{}{}
	}()
	waitForSnapshot(t, ctrl, func(s Snapshot) bool { return s.VMRunning == 1 && s.VMQueued == 1 })

	leaseB, decision, err := ctrl.Acquire(context.Background(), Request{UserID: "u-b", AgentID: "agent", SessionID: "b-running"}, nil)
	if err != nil {
		t.Fatalf("Acquire B: %v", err)
	}
	if decision != DecisionAdmitted || leaseB == nil {
		t.Fatalf("B decision = %q lease nil=%v", decision, leaseB == nil)
	}
	leaseB.Release()
	select {
	case <-headGranted:
		t.Fatal("blocked queue head should not be granted while u-a is still running")
	default:
	}
}

func TestLocalAdmissionUpdateDisabledDrainsQueued(t *testing.T) {
	enabled := true
	ctrl := NewLocal(config.WebChatAdmissionCfg{
		Enabled:             &enabled,
		VMRunningMax:        1,
		VMQueuedMax:         2,
		UserRunningMaxPerVM: 2,
		UserQueuedMaxPerVM:  2,
	})
	firstLease, _, err := ctrl.Acquire(context.Background(), Request{UserID: "u-1", AgentID: "agent", SessionID: "s-1"}, nil)
	if err != nil {
		t.Fatalf("Acquire first: %v", err)
	}
	defer firstLease.Release()

	granted := make(chan *Lease, 1)
	go func() {
		lease, _, err := ctrl.Acquire(context.Background(), Request{UserID: "u-2", AgentID: "agent", SessionID: "s-2"}, nil)
		if err != nil {
			t.Errorf("Acquire queued: %v", err)
			return
		}
		granted <- lease
	}()
	waitForSnapshot(t, ctrl, func(s Snapshot) bool { return s.VMQueued == 1 })

	disabled := false
	ctrl.Update(config.WebChatAdmissionCfg{Enabled: &disabled})
	select {
	case lease := <-granted:
		if lease == nil {
			t.Fatal("queued lease is nil")
		}
		lease.Release()
	case <-time.After(2 * time.Second):
		t.Fatal("queued acquire was not granted after disabling admission")
	}
}

func waitForSnapshot(t *testing.T, ctrl *Local, ok func(Snapshot) bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if ok(ctrl.Snapshot()) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("snapshot condition not met: %+v", ctrl.Snapshot())
}
