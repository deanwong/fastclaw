package pubsub

import (
	"context"

	"github.com/fastclaw-ai/fastclaw/internal/redisx"
)

type RedisPublisher struct {
	client  redisx.Client
	channel string
}

func NewRedisPublisher(client redisx.Client, channel string) *RedisPublisher {
	if channel == "" {
		channel = DefaultChannel
	}
	return &RedisPublisher{client: client, channel: channel}
}

func (b *RedisPublisher) Publish(ctx context.Context, msg []byte) error {
	if b == nil || b.client == nil || b.channel == "" {
		return nil
	}
	return b.client.Publish(ctx, b.channel, msg).Err()
}

type RedisSubscriber struct {
	client  redisx.Client
	channel string
}

func NewRedisSubscriber(client redisx.Client, channel string) *RedisSubscriber {
	if channel == "" {
		channel = DefaultChannel
	}
	return &RedisSubscriber{client: client, channel: channel}
}

func (l *RedisSubscriber) Subscribe(ctx context.Context) (Subscription[[]byte], error) {
	if l == nil || l.client == nil || l.channel == "" {
		return nil, nil
	}
	pubsub := l.client.Subscribe(ctx, l.channel)
	if _, err := pubsub.Receive(ctx); err != nil {
		_ = pubsub.Close()
		return nil, err
	}
	sub := newSyncSubscription[[]byte](64)
	go func() {
		defer sub.Close()
		defer pubsub.Close()
		ch := pubsub.Channel()
		for {
			select {
			case <-ctx.Done():
				return
			case msg, ok := <-ch:
				if !ok {
					return
				}
				if !sub.send(ctx, []byte(msg.Payload)) {
					return
				}
			}
		}
	}()
	return sub, nil
}

var _ Publisher[[]byte] = (*RedisPublisher)(nil)
var _ Subscriber[[]byte] = (*RedisSubscriber)(nil)
