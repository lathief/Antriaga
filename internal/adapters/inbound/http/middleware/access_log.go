package middleware

import (
	"errors"
	"log/slog"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/lathief/Antriaga/internal/platform/logger"
)

// AccessLog emits redacted structured http.request_completed logs.
func AccessLog(log *slog.Logger, logHealthcheck bool) fiber.Handler {
	return func(c fiber.Ctx) error {
		start := time.Now()
		err := c.Next()
		path := c.Path()
		if !logHealthcheck && (path == "/health/live" || path == "/health/ready") {
			return err
		}

		status := c.Response().StatusCode()
		if err != nil {
			var fiberErr *fiber.Error
			if errors.As(err, &fiberErr) {
				status = fiberErr.Code
			} else if status < 400 {
				status = fiber.StatusInternalServerError
			}
		}

		log.Info("request completed",
			slog.String("event", logger.EventHTTPRequestCompleted),
			slog.String("request_id", GetRequestID(c)),
			slog.String("method", c.Method()),
			slog.String("path", path),
			slog.Int("http_status", status),
			slog.Int64("duration_ms", time.Since(start).Milliseconds()),
		)
		return err
	}
}
