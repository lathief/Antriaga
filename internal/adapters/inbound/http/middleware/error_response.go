package middleware

import (
	"github.com/gofiber/fiber/v3"
	"github.com/lathief/Antriaga/internal/domain"
)

// ErrorBody matches the §12.5 HTTP error envelope.
type ErrorBody struct {
	Code      string                    `json:"code"`
	Message   string                    `json:"message"`
	RequestID string                    `json:"request_id"`
	Details   []domain.ValidationDetail `json:"details,omitempty"`
}

// ErrorEnvelope wraps ErrorBody in {"error": ...}.
type ErrorEnvelope struct {
	Error ErrorBody `json:"error"`
}

// WriteError writes a standardized §12.5 JSON error response with the request correlation ID.
func WriteError(c fiber.Ctx, status int, code, message string, details ...domain.ValidationDetail) error {
	return c.Status(status).JSON(ErrorEnvelope{
		Error: ErrorBody{
			Code:      code,
			Message:   message,
			RequestID: GetRequestID(c),
			Details:   details,
		},
	})
}
