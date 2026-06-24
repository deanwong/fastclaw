package taskqueue

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/fastclaw-ai/fastclaw/internal/bus"
)

func TestQueueDrainRejectsNewTasksAndWaitsRunning(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	q := NewQueue(1, time.Minute, func(ctx context.Context, task *Task) (string, error) {
		close(started)
		select {
		case <-release:
			return "ok", nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	})
	defer q.Stop()

	if _, err := q.Submit(context.Background(), "agent", "chat", bus.InboundMessage{}, "acct"); err != nil {
		t.Fatalf("Submit: %v", err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("task did not start")
	}

	drained := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		drained <- q.Drain(ctx)
	}()
	waitForDraining(t, q)

	if _, err := q.Submit(context.Background(), "agent", "chat", bus.InboundMessage{}, "acct"); !errors.Is(err, ErrDraining) {
		t.Fatalf("Submit while draining err = %v, want ErrDraining", err)
	}

	select {
	case err := <-drained:
		t.Fatalf("Drain returned before running task finished: %v", err)
	case <-time.After(50 * time.Millisecond):
	}

	close(release)
	select {
	case err := <-drained:
		if err != nil {
			t.Fatalf("Drain: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Drain did not return after task finished")
	}
}

func waitForDraining(t *testing.T, q *Queue) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if q.IsDraining() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("queue did not enter draining state")
}

func TestQueueDrainTimeoutCancelsRunningTask(t *testing.T) {
	started := make(chan struct{})
	q := NewQueue(1, time.Minute, func(ctx context.Context, task *Task) (string, error) {
		close(started)
		<-ctx.Done()
		return "", ctx.Err()
	})
	defer q.Stop()

	if _, err := q.Submit(context.Background(), "agent", "chat", bus.InboundMessage{}, "acct"); err != nil {
		t.Fatalf("Submit: %v", err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("task did not start")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := q.Drain(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Drain err = %v, want DeadlineExceeded", err)
	}
}
