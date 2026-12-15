package domain

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestRetryPolicyExponentialScheduleAndJitter(t *testing.T) {
	policyNoJitter := RetryPolicy{
		BaseDelay:     5 * time.Second,
		MaxDelay:      15 * time.Minute,
		JitterPercent: 0,
	}
	require.Equal(t, 5*time.Second, policyNoJitter.NextDelay(1, 0))
	require.Equal(t, 10*time.Second, policyNoJitter.NextDelay(2, 0))
	require.Equal(t, 20*time.Second, policyNoJitter.NextDelay(3, 0))
	require.Equal(t, 40*time.Second, policyNoJitter.NextDelay(4, 0))
	require.Equal(t, 15*time.Minute, policyNoJitter.NextDelay(20, 0))
	require.Equal(t, 15*time.Minute, policyNoJitter.NextDelay(100, 0))

	// Jitter 20% at rand=0.5 adds +10% (5s -> 5.5s).
	policyHalfJitter := RetryPolicy{
		BaseDelay:     5 * time.Second,
		MaxDelay:      15 * time.Minute,
		JitterPercent: 20,
		RandFloat64:   func() float64 { return 0.5 },
	}
	require.Equal(t, 5500*time.Millisecond, policyHalfJitter.NextDelay(1, 0))

	// Retry-After floor is respected and clamped at MaxDelay.
	require.Equal(t, 30*time.Second, policyNoJitter.NextDelay(1, 30*time.Second))
	require.Equal(t, 15*time.Minute, policyNoJitter.NextDelay(1, 2*time.Hour))

	// Jitter never pushes delay above MaxDelay.
	policyMaxJitter := RetryPolicy{
		BaseDelay:     10 * time.Minute,
		MaxDelay:      15 * time.Minute,
		JitterPercent: 20,
		RandFloat64:   func() float64 { return 0.99 },
	}
	require.LessOrEqual(t, policyMaxJitter.NextDelay(2, 0), 15*time.Minute)
}

func TestPublishBackoffSchedule(t *testing.T) {
	require.Equal(t, 1*time.Second, PublishBackoff(1))
	require.Equal(t, 2*time.Second, PublishBackoff(2))
	require.Equal(t, 4*time.Second, PublishBackoff(3))
	require.Equal(t, 8*time.Second, PublishBackoff(4))
	require.Equal(t, 16*time.Second, PublishBackoff(5))
	require.Equal(t, 32*time.Second, PublishBackoff(6))
	require.Equal(t, 60*time.Second, PublishBackoff(7))
	require.Equal(t, 60*time.Second, PublishBackoff(50))
}
