package middleware

import (
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
)

const (
	// HeaderRequestID is the HTTP header carrying correlation request IDs.
	HeaderRequestID = "X-Request-ID"
	requestIDLocal  = "antriaga.request_id"
)

// RequestID propagates a safe caller X-Request-ID or generates a new UUIDv7.
func RequestID() fiber.Handler {
	return func(c fiber.Ctx) error {
		reqID := strings.TrimSpace(c.Get(HeaderRequestID))
		if !isValidRequestID(reqID) {
			if id, err := uuid.NewV7(); err == nil {
				reqID = "req-" + id.String()
			} else {
				reqID = "req-" + uuid.NewString()
			}
		}
		c.Locals(requestIDLocal, reqID)
		c.Set(HeaderRequestID, reqID)
		return c.Next()
	}
}

// GetRequestID retrieves the request ID stored by RequestID middleware.
func GetRequestID(c fiber.Ctx) string {
	if v, ok := c.Locals(requestIDLocal).(string); ok {
		return v
	}
	return ""
}

func isValidRequestID(s string) bool {
	if len(s) == 0 || len(s) > 128 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 0x21 || s[i] > 0x7E {
			return false
		}
	}
	return true
}
