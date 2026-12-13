package middleware

import (
	"context"
	"errors"

	"github.com/gofiber/fiber/v3"
	"github.com/lathief/Antriaga/internal/application/authentication"
	"github.com/lathief/Antriaga/internal/domain"
)

const (
	// HeaderAPIKey is the mandatory client authentication header (§27.4).
	HeaderAPIKey   = "X-API-Key"
	principalLocal = "antriaga.auth_principal"
)

// Authenticator validates a raw API key and returns a verified AuthPrincipal.
type Authenticator interface {
	Authenticate(ctx context.Context, rawAPIKey string) (domain.AuthPrincipal, error)
}

// Auth enforces single X-API-Key header authentication and injects AuthPrincipal into locals (§27.4).
func Auth(auth Authenticator, maxKeyLen int) fiber.Handler {
	if maxKeyLen <= 0 {
		maxKeyLen = 256
	}
	return func(c fiber.Ctx) error {
		values := c.Request().Header.PeekAll(HeaderAPIKey)
		if len(values) != 1 {
			return WriteError(c, fiber.StatusUnauthorized, "INVALID_API_KEY", "invalid or missing API key")
		}
		rawKey := string(values[0])
		if len(rawKey) == 0 || len(rawKey) > maxKeyLen {
			return WriteError(c, fiber.StatusUnauthorized, "INVALID_API_KEY", "invalid or missing API key")
		}

		principal, err := auth.Authenticate(c.Context(), rawKey)
		if err != nil {
			if errors.Is(err, authentication.ErrAuthBackendUnavailable) {
				return WriteError(c, fiber.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "authentication service temporarily unavailable")
			}
			return WriteError(c, fiber.StatusUnauthorized, "INVALID_API_KEY", "invalid or missing API key")
		}

		c.Locals(principalLocal, principal)
		return c.Next()
	}
}

// GetPrincipal extracts the verified AuthPrincipal stored by Auth middleware.
func GetPrincipal(c fiber.Ctx) (domain.AuthPrincipal, bool) {
	p, ok := c.Locals(principalLocal).(domain.AuthPrincipal)
	return p, ok
}

// RequireScope enforces that the authenticated principal grants the required scope (§27.4).
func RequireScope(scope string) fiber.Handler {
	return func(c fiber.Ctx) error {
		principal, ok := GetPrincipal(c)
		if !ok {
			return WriteError(c, fiber.StatusUnauthorized, "INVALID_API_KEY", "invalid or missing API key")
		}
		if !principal.HasScope(scope) {
			return WriteError(c, fiber.StatusForbidden, "INSUFFICIENT_SCOPE", "API key lacks required scope")
		}
		return c.Next()
	}
}
