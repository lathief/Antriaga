package domain

import (
	"math"
	"time"
)

// RetryPolicy computes bounded exponential backoff with uniform jitter (§9.4).
//
// Formula:
//
//	delay = min(base_delay * 2^(attempt_number - 1), max_delay)
//	actual_delay = delay + uniform_random(0, delay * jitter_percent/100)
type RetryPolicy struct {
	BaseDelay     time.Duration
	MaxDelay      time.Duration
	JitterPercent int
	// RandFloat64 returns a uniform float in [0.0, 1.0). If nil, jitter is 0.
	RandFloat64 func() float64
}

// NextDelay calculates the retry delay for a failed attemptNumber (>= 1).
// If retryAfter > 0 (e.g. HTTP 429 Retry-After), it acts as a minimum floor before clamping to MaxDelay.
func (p RetryPolicy) NextDelay(attemptNumber int, retryAfter time.Duration) time.Duration {
	if attemptNumber < 1 {
		attemptNumber = 1
	}
	base := p.BaseDelay
	if base <= 0 {
		base = 5 * time.Second
	}
	maxDelay := p.MaxDelay
	if maxDelay < base {
		maxDelay = base
	}

	// Guard against shift overflow for large attempt numbers.
	shift := attemptNumber - 1
	var delay time.Duration
	if shift >= 60 {
		delay = maxDelay
	} else {
		factor := int64(1) << shift
		if base > maxDelay/time.Duration(factor) {
			delay = maxDelay
		} else {
			delay = base * time.Duration(factor)
		}
	}

	if retryAfter > delay {
		delay = retryAfter
	}
	if delay > maxDelay {
		delay = maxDelay
	}

	jitterPct := p.JitterPercent
	if jitterPct < 0 {
		jitterPct = 0
	}
	if jitterPct > 0 && p.RandFloat64 != nil {
		r := p.RandFloat64()
		if r < 0 {
			r = 0
		}
		if r >= 1 {
			r = math.Nextafter(1, 0)
		}
		maxJitter := float64(delay) * (float64(jitterPct) / 100.0)
		delay += time.Duration(r * maxJitter)
	}

	if delay > maxDelay {
		delay = maxDelay
	}
	return delay
}

// PublishBackoff computes dispatcher outbox publish retry backoff starting at 1s and capped at 60s (§9.1).
func PublishBackoff(publishAttempts int) time.Duration {
	if publishAttempts < 1 {
		publishAttempts = 1
	}
	const (
		minBackoff = 1 * time.Second
		maxBackoff = 60 * time.Second
	)
	shift := publishAttempts - 1
	if shift >= 6 {
		return maxBackoff
	}
	d := minBackoff * time.Duration(int64(1)<<shift)
	if d > maxBackoff {
		return maxBackoff
	}
	return d
}
