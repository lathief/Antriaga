package capacity

import (
	"math"
	"sync"
	"time"

	"github.com/lathief/Antriaga/internal/application/ports"
)

type tokenBucket struct {
	tokens     float64
	lastRefill time.Time
}

// LocalTokenBucketLimiter enforces an in-memory per-key token bucket independent of Redis (§28.2).
type LocalTokenBucketLimiter struct {
	mu         sync.Mutex
	rps        float64
	burst      float64
	maxBuckets int
	clock      ports.Clock
	buckets    map[string]*tokenBucket
}

// NewLocalTokenBucketLimiter creates a bounded local token bucket limiter (burst = rps).
func NewLocalTokenBucketLimiter(rps int, maxBuckets int, clock ports.Clock) *LocalTokenBucketLimiter {
	if rps <= 0 {
		rps = 1
	}
	if maxBuckets <= 0 {
		maxBuckets = 10000
	}
	return &LocalTokenBucketLimiter{
		rps:        float64(rps),
		burst:      float64(rps),
		maxBuckets: maxBuckets,
		clock:      clock,
		buckets:    make(map[string]*tokenBucket),
	}
}

// Allow checks if key has >= 1 token available. When denied, retryAfterSeconds is >= 1.
func (l *LocalTokenBucketLimiter) Allow(key string) (bool, int) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.clock.Now().UTC()
	b, ok := l.buckets[key]
	if !ok {
		if len(l.buckets) >= l.maxBuckets {
			l.evictFullIdleBuckets(now)
			if len(l.buckets) >= l.maxBuckets {
				return false, 1
			}
		}
		b = &tokenBucket{tokens: l.burst, lastRefill: now}
		l.buckets[key] = b
	} else {
		l.refill(b, now)
	}

	if b.tokens >= 1.0 {
		b.tokens -= 1.0
		return true, 0
	}

	deficit := 1.0 - b.tokens
	retrySec := int(math.Ceil(deficit / l.rps))
	if retrySec < 1 {
		retrySec = 1
	}
	return false, retrySec
}

func (l *LocalTokenBucketLimiter) refill(b *tokenBucket, now time.Time) {
	elapsed := now.Sub(b.lastRefill).Seconds()
	if elapsed <= 0 {
		return
	}
	b.tokens = math.Min(l.burst, b.tokens+elapsed*l.rps)
	b.lastRefill = now
}

func (l *LocalTokenBucketLimiter) evictFullIdleBuckets(now time.Time) {
	for k, b := range l.buckets {
		l.refill(b, now)
		if b.tokens >= l.burst {
			delete(l.buckets, k)
		}
	}
}
