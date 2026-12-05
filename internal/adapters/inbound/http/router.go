package httpadapter

import (
	"log/slog"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/recover"
	"github.com/lathief/Antriaga/internal/adapters/inbound/http/middleware"
	"github.com/lathief/Antriaga/internal/platform/config"
)

// NewRouter builds the Fiber v3 HTTP application for Antriaga API.
func NewRouter(cfg config.APIConfig, log *slog.Logger) *fiber.App {
	app := fiber.New(fiber.Config{
		AppName:   cfg.AppName,
		BodyLimit: cfg.JobMaxPayloadBytes,
	})

	app.Use(middleware.RequestID())
	app.Use(middleware.AccessLog(log, cfg.LogAccessHealthcheck))
	app.Use(recover.New())

	app.Get("/health/live", func(c fiber.Ctx) error {
		return c.Status(fiber.StatusOK).JSON(fiber.Map{"status": "ok"})
	})

	return app
}
