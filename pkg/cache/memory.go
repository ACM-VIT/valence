package cache

import (
	"context"
	"slices"
	"sync"
	"time"
)

// Memory is a process-local cache. Its zero value is ready for use.
type Memory struct {
	mu      sync.Mutex
	entries map[string]entry
}

type entry struct {
	data      []byte
	expiresAt time.Time
}

var _ Cache = (*Memory)(nil)

func (c *Memory) Get(ctx context.Context, key string) ([]byte, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	value, ok := c.entries[key]
	if !ok {
		return nil, false, nil
	}
	if !value.expiresAt.IsZero() && !value.expiresAt.After(time.Now()) {
		delete(c.entries, key)
		return nil, false, nil
	}
	return slices.Clone(value.data), true, nil
}

// Set stores a copy of value. A zero TTL keeps the value until it is deleted
// or replaced. A negative TTL expires it immediately.
func (c *Memory) Set(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	if ttl < 0 {
		delete(c.entries, key)
		return nil
	}
	if c.entries == nil {
		c.entries = make(map[string]entry)
	}
	e := entry{data: slices.Clone(value)}
	if ttl > 0 {
		e.expiresAt = time.Now().Add(ttl)
	}
	c.entries[key] = e
	return nil
}

func (c *Memory) Delete(ctx context.Context, keys ...string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, key := range keys {
		delete(c.entries, key)
	}
	return nil
}
