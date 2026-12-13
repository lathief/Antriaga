package capacity_test

import (
	"testing"
	"time"

	"github.com/lathief/Antriaga/internal/application/capacity"
	"github.com/stretchr/testify/require"
)

type stepClock struct{ now time.Time }

func (c *stepClock) Now() time.Time { return c.now }

func TestLocalTokenBucketLimiter_BurstRefillAndMaxBucketsEviction(t *testing.T) {
	clk := &stepClock{now: time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)}
	lim := capacity.NewLocalTokenBucketLimiter(2, 2, clk)

	// Burst of 2 allowed, 3rd denied with Retry-After >= 1
	ok, _ := lim.Allow("c1")
	require.True(t, ok)
	ok, _ = lim.Allow("c1")
	require.True(t, ok)
	ok, retrySec := lim.Allow("c1")
	require.False(t, ok)
	require.GreaterOrEqual(t, retrySec, 1)

	// Second client fills maxBuckets=2
	ok, _ = lim.Allow("c2")
	require.True(t, ok)

	// Third client rejected while both buckets are not full
	ok, retrySec = lim.Allow("c3")
	require.False(t, ok)
	require.Equal(t, 1, retrySec)

	// Advance 2 seconds -> idle buckets refill to full and get evicted for c3
	clk.now = clk.now.Add(2 * time.Second)
	ok, _ = lim.Allow("c3")
	require.True(t, ok)
}
