package pubsub

import (
	"context"
	"sync"
)

// Publisher emits payloads to a shared transport.
type Publisher[T any] interface {
	Publish(ctx context.Context, msg T) error
}

// Subscription yields payloads received from a shared transport.
type Subscription[T any] interface {
	C() <-chan T
	Close() error
}

// Subscriber listens for payloads from a shared transport.
type Subscriber[T any] interface {
	Subscribe(ctx context.Context) (Subscription[T], error)
}

type syncSub[T any] struct {
	ch   chan T
	once sync.Once
}

func newSyncSubscription[T any](buf int) *syncSub[T] {
	if buf <= 0 {
		buf = 16
	}
	return &syncSub[T]{ch: make(chan T, buf)}
}

func (s *syncSub[T]) C() <-chan T { return s.ch }

func (s *syncSub[T]) send(ctx context.Context, msg T) bool {
	select {
	case s.ch <- msg:
		return true
	case <-ctx.Done():
		return false
	}
}

func (s *syncSub[T]) Close() error {
	s.once.Do(func() {
		close(s.ch)
	})
	return nil
}
