package events

import (
	"context"
	"errors"
	"slices"
	"sync"
)

// Memory is a process-local bus. Its zero value is ready for use.
type Memory struct {
	mu   sync.RWMutex
	subs map[string][]*subscription
}

type subscription struct {
	ctx context.Context
	fn  func(Event)
}

var _ Bus = (*Memory)(nil)

// Publish calls matching subscribers synchronously, outside the bus lock.
func (b *Memory) Publish(ctx context.Context, topic string, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	b.mu.RLock()
	subs := slices.Clone(b.subs[topic])
	b.mu.RUnlock()

	for _, sub := range subs {
		if err := ctx.Err(); err != nil {
			return err
		}
		if sub.ctx.Err() == nil {
			sub.fn(Event{Topic: topic, Data: slices.Clone(data)})
		}
	}
	return nil
}

// Subscribe registers fn immediately and removes it when ctx is canceled.
// A callback may run concurrently if there are concurrent publishers.
func (b *Memory) Subscribe(ctx context.Context, topic string, fn func(Event)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if fn == nil {
		return errors.New("events: nil subscriber")
	}
	sub := &subscription{ctx: ctx, fn: fn}
	b.mu.Lock()
	if b.subs == nil {
		b.subs = make(map[string][]*subscription)
	}
	b.subs[topic] = append(b.subs[topic], sub)
	b.mu.Unlock()

	context.AfterFunc(ctx, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		subs := slices.DeleteFunc(b.subs[topic], func(s *subscription) bool { return s == sub })
		if len(subs) == 0 {
			delete(b.subs, topic)
		} else {
			b.subs[topic] = subs
		}
	})
	return nil
}
