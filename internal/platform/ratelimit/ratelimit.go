// Package ratelimit decides how fast a caller may go, with a token bucket:
// it holds Burst tokens, refills at Rate tokens a second, and a request takes
// what it costs, or waits.
package ratelimit

import (
	"context"
	"math"
	"sync"
	"time"
)

// A Limit is a bucket's two numbers.
type Limit struct {
	Rate  float64 // tokens a second, back into the bucket
	Burst int64   // the most it holds: a burst this big is fine
}

// A Result is what the bucket said.
type Result struct {
	Allowed bool
	Left    int64         // whole tokens left
	Wait    time.Duration // refused: until there's enough for this cost
	Full    time.Duration // until the bucket is full again
}

// A Limiter keeps buckets, each under its own key.
type Limiter interface {
	Take(ctx context.Context, key string, limit Limit, cost int64) (Result, error)
}

// Memory keeps its buckets in this process. Two copies of a service each
// have their own, so it's for tests, and for one copy only.
type Memory struct {
	mu      sync.Mutex
	buckets map[string]bucket
	now     func() time.Time
}

type bucket struct {
	tokens float64
	at     time.Time
}

// NewMemory returns a Limiter that keeps its buckets in memory.
func NewMemory() *Memory {
	return &Memory{buckets: map[string]bucket{}, now: time.Now}
}

func (m *Memory) Take(_ context.Context, key string, limit Limit, cost int64) (Result, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	b, ok := m.buckets[key]
	if !ok {
		b = bucket{tokens: float64(limit.Burst), at: now}
	}
	// What has dripped back in since the last take, up to the brim.
	b.tokens = min(float64(limit.Burst), b.tokens+now.Sub(b.at).Seconds()*limit.Rate)
	b.at = now
	res := Result{Allowed: b.tokens >= float64(cost)}
	if res.Allowed {
		b.tokens -= float64(cost)
	} else {
		res.Wait = seconds((float64(cost) - b.tokens) / limit.Rate)
	}
	m.buckets[key] = b
	res.Left = int64(b.tokens)
	res.Full = seconds((float64(limit.Burst) - b.tokens) / limit.Rate)
	return res, nil
}

// seconds is s seconds, rounded up to the millisecond.
func seconds(s float64) time.Duration {
	return time.Duration(math.Ceil(s*1000)) * time.Millisecond
}
