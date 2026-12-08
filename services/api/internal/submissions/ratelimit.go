package submissions

import (
	"context"
	"fmt"
	"sync"
	"time"

	"connectrpc.com/connect"

	"github.com/ACM-VIT/valence/gen/go/db"
	v1 "github.com/ACM-VIT/valence/gen/go/valence/v1"
)

type submitCooldown interface {
	Take(userID int64) time.Duration
}

type memorySubmitCooldown struct {
	mu        sync.Mutex
	duration  time.Duration
	now       func() time.Time
	nextSweep time.Time
	next      map[int64]time.Time
}

func newSubmitCooldown(duration time.Duration, now func() time.Time) *memorySubmitCooldown {
	return &memorySubmitCooldown{duration: duration, now: now, next: make(map[int64]time.Time)}
}

func (c *memorySubmitCooldown) Take(userID int64) time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.now()
	if !now.Before(c.nextSweep) {
		for id, deadline := range c.next {
			if !now.Before(deadline) {
				delete(c.next, id)
			}
		}
		c.nextSweep = now.Add(c.duration)
	}

	if wait := c.next[userID].Sub(now); wait > 0 {
		return wait
	}
	c.next[userID] = now.Add(c.duration)
	return 0
}

func (s *Service) checkActiveSubmissions(ctx context.Context, q *db.Queries, userID int64) error {
	count, err := q.CountActiveSubmissions(ctx, userID)
	if err != nil {
		return fmt.Errorf("count active submissions: %w", err)
	}
	if count >= s.limits.MaxActive {
		return submissionLimited("too many active submissions", s.limits.Cooldown)
	}
	return nil
}

func submissionLimited(reason string, retry time.Duration) *connect.Error {
	seconds := int64(retry / time.Second)
	if retry%time.Second > 0 {
		seconds++
	}
	rpcErr := connect.NewError(connect.CodeResourceExhausted, fmt.Errorf("%s, try again in %ds", reason, seconds))
	if detail, err := connect.NewErrorDetail(&v1.SubmissionRetryInfo{RetryAfterSeconds: seconds}); err == nil {
		rpcErr.AddDetail(detail)
	}
	return rpcErr
}
