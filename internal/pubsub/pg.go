package pubsub

import (
	"context"
	"database/sql"
	"time"

	"github.com/lib/pq"
)

const DefaultChannel = "fastclaw.pubsub"

type PGBroadcaster struct {
	db      *sql.DB
	channel string
}

func NewPGBroadcaster(db *sql.DB, channel string) *PGBroadcaster {
	if channel == "" {
		channel = DefaultChannel
	}
	return &PGBroadcaster{db: db, channel: channel}
}

func (b *PGBroadcaster) Publish(ctx context.Context, sig []byte) error {
	if b == nil || b.db == nil || b.channel == "" {
		return nil
	}
	_, err := b.db.ExecContext(ctx, `SELECT pg_notify($1, $2)`, b.channel, string(sig))
	return err
}

type pgSubscription struct {
	ch   chan []byte
	done chan struct{}
}

func (s *pgSubscription) C() <-chan []byte { return s.ch }

func (s *pgSubscription) Close() error {
	select {
	case <-s.done:
		return nil
	default:
		close(s.done)
		return nil
	}
}

type PGListener struct {
	dsn     string
	channel string
}

func NewPGListener(dsn, channel string) *PGListener {
	if channel == "" {
		channel = DefaultChannel
	}
	return &PGListener{dsn: dsn, channel: channel}
}

func (l *PGListener) Subscribe(ctx context.Context) (Subscription[[]byte], error) {
	if l == nil || l.dsn == "" || l.channel == "" {
		return nil, nil
	}
	min := time.Second
	max := 30 * time.Second
	reconnect := time.Second
	pl := pq.NewListener(l.dsn, min, max, func(ev pq.ListenerEventType, err error) {
		if ev == pq.ListenerEventDisconnected || ev == pq.ListenerEventConnectionAttemptFailed {
			reconnect = time.Second
		}
	})
	if err := pl.Listen(l.channel); err != nil {
		_ = pl.Close()
		return nil, err
	}
	sub := &pgSubscription{ch: make(chan []byte, 64), done: make(chan struct{})}
	go func() {
		defer close(sub.ch)
		defer pl.Close()
		for {
			select {
			case <-ctx.Done():
				return
			case <-sub.done:
				return
			case n, ok := <-pl.Notify:
				if !ok || n == nil {
					time.Sleep(reconnect)
					if reconnect < 5*time.Second {
						reconnect *= 2
					}
					continue
				}
				select {
				case sub.ch <- []byte(n.Extra):
				case <-ctx.Done():
					return
				case <-sub.done:
					return
				}
			}
		}
	}()
	return sub, nil
}

var _ Publisher[[]byte] = (*PGBroadcaster)(nil)
var _ Subscriber[[]byte] = (*PGListener)(nil)
