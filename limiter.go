package main

import (
	"context"
	"sync"
	"time"
)

type limiter struct {
	mu      sync.Mutex
	rate    float64
	tokens  float64
	last    time.Time
	changed chan struct{}
}

func (limit *limiter) set(bytes int64) {
	limit.mu.Lock()
	defer limit.mu.Unlock()
	if limit.changed != nil {
		close(limit.changed)
	}
	limit.changed = make(chan struct{})
	limit.rate, limit.tokens, limit.last = float64(bytes), 0, time.Now()
}

func (limit *limiter) wait(ctx context.Context, bytes int) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		limit.mu.Lock()
		if limit.rate == 0 {
			limit.mu.Unlock()
			return nil
		}
		now := time.Now()
		limit.tokens = min(max(32768, min(limit.rate/8, 262144)), limit.tokens+now.Sub(limit.last).Seconds()*limit.rate)
		limit.last = now
		if limit.tokens >= float64(bytes) {
			limit.tokens -= float64(bytes)
			limit.mu.Unlock()
			return nil
		}
		delay := time.Duration((float64(bytes) - limit.tokens) / limit.rate * float64(time.Second))
		changed := limit.changed
		limit.mu.Unlock()
		timer := time.NewTimer(max(time.Millisecond, delay))
		select {
		case <-ctx.Done():
		case <-changed:
		case <-timer.C:
		}
		timer.Stop()
	}
}
