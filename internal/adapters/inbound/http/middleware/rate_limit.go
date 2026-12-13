package middleware

import (
	"strconv"

	"github.com/gofiber/fiber/v3"
)

// RateLimiter checks whether a key is allowed within the local rate budget.
type RateLimiter interface {
	Allow(key string) (allowed bool, retryAfterSeconds int)
}

// PreAuthIPRateLimit applies a local per-IP rate limit BEFORE auth DB lookup (§27.4, §28.2).
func PreAuthIPRateLimit(limiter RateLimiter) fiber.Handler {
	return func(c fiber.Ctx) error {
		if limiter == nil {
			return c.Next()
		}
		if ok, retryAfter := limiter.Allow(c.IP()); !ok {
			c.Set("Retry-After", strconv.Itoa(retryAfter))
			return WriteError(c, fiber.StatusTooManyRequests, "RATE_LIMITED", "rate limit exceeded")
		}
		return c.Next()
	}
}

// ClientRateLimit applies a local per-client rate limit AFTER authentication (§28.2).
func ClientRateLimit(limiter RateLimiter) fiber.Handler {
	return func(c fiber.Ctx) error {
		if limiter == nil {
			return c.Next()
		}
		principal, ok := GetPrincipal(c)
		if !ok {
			return WriteError(c, fiber.StatusUnauthorized, "INVALID_API_KEY", "invalid or missing API key")
		}
		if ok, retryAfter := limiter.Allow(principal.ClientID); !ok {
			c.Set("Retry-After", strconv.Itoa(retryAfter))
			return WriteError(c, fiber.StatusTooManyRequests, "RATE_LIMITED", "client rate limit exceeded")
		}
		return c.Next()
	}
}
