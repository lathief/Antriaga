package httpadapter

import (
	"errors"
	"log/slog"

	"github.com/gofiber/contrib/v3/swaggo"
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/adaptor"
	"github.com/gofiber/fiber/v3/middleware/recover"
	_ "github.com/lathief/Antriaga/docs" // Register Swaggo generated docs
	"github.com/lathief/Antriaga/internal/adapters/inbound/http/handlers"
	"github.com/lathief/Antriaga/internal/adapters/inbound/http/middleware"
	"github.com/lathief/Antriaga/internal/domain"
	"github.com/lathief/Antriaga/internal/platform/config"
	"github.com/lathief/Antriaga/internal/platform/metrics"
)

// RouterDeps holds optional/required dependencies for wiring the HTTP router.
type RouterDeps struct {
	Auth           middleware.Authenticator
	PreAuthLimiter middleware.RateLimiter
	ClientLimiter  middleware.RateLimiter
	JobCreator     handlers.JobCreator
	JobQuerier     handlers.JobQuerier
	Readiness      handlers.ReadinessChecker
	Metrics        *metrics.APIMetrics
}

// NewRouter builds the Fiber v3 HTTP application for Antriaga API (§12, §14).
func NewRouter(cfg config.APIConfig, log *slog.Logger, deps RouterDeps) *fiber.App {
	maxBodyBytes := cfg.JobMaxPayloadBytes
	if maxBodyBytes <= 0 {
		maxBodyBytes = 262144
	}
	app := fiber.New(fiber.Config{
		AppName:      cfg.AppName,
		BodyLimit:    maxBodyBytes + 64*1024, // Hard transport cap above exact JSON-enveloped limit
		ErrorHandler: fiberErrorHandler,
	})

	app.Use(middleware.RequestID())
	app.Use(middleware.AccessLog(log, cfg.LogAccessHealthcheck))
	app.Use(recover.New())
	app.Use(func(c fiber.Ctx) error {
		if len(c.Body()) > maxBodyBytes {
			return middleware.WriteError(c, fiber.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "request body exceeds maximum allowed size")
		}
		return c.Next()
	})

	healthHandler := handlers.NewHealthHandler(deps.Readiness)
	app.Get("/health/live", healthHandler.Live)
	app.Get("/health/ready", healthHandler.Ready)

	if deps.Metrics != nil {
		app.Get("/metrics", adaptor.HTTPHandler(deps.Metrics.Handler()))
	}

	if cfg.EnableSwagger {
		app.Get("/swagger/*", swaggo.HandlerDefault)
	}

	if deps.Auth != nil && deps.JobCreator != nil && deps.JobQuerier != nil {
		jobsHandler := handlers.NewJobsHandler(deps.JobCreator, deps.JobQuerier, deps.Metrics)
		v1 := app.Group("/api/v1",
			middleware.PreAuthIPRateLimit(deps.PreAuthLimiter),
			middleware.Auth(deps.Auth, cfg.AuthMaxAPIKeyLength, deps.Metrics),
			middleware.ClientRateLimit(deps.ClientLimiter),
		)
		v1.Post("/jobs", middleware.RequireScope(domain.ScopeJobsCreate, deps.Metrics), jobsHandler.CreateJob)
		v1.Get("/jobs", middleware.RequireScope(domain.ScopeJobsRead, deps.Metrics), jobsHandler.ListJobs)
		v1.Get("/jobs/:id", middleware.RequireScope(domain.ScopeJobsRead, deps.Metrics), jobsHandler.GetJob)
		v1.Get("/jobs/:id/attempts", middleware.RequireScope(domain.ScopeJobsRead, deps.Metrics), jobsHandler.GetJobAttempts)
	}

	return app
}

func fiberErrorHandler(c fiber.Ctx, err error) error {
	var fiberErr *fiber.Error
	if errors.As(err, &fiberErr) {
		switch fiberErr.Code {
		case fiber.StatusRequestEntityTooLarge:
			return middleware.WriteError(c, fiber.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "request body exceeds maximum allowed size")
		case fiber.StatusNotFound:
			return middleware.WriteError(c, fiber.StatusNotFound, "NOT_FOUND", "route not found")
		case fiber.StatusMethodNotAllowed:
			return middleware.WriteError(c, fiber.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "method not allowed")
		default:
			return middleware.WriteError(c, fiberErr.Code, "INVALID_REQUEST", fiberErr.Message)
		}
	}
	return middleware.WriteError(c, fiber.StatusInternalServerError, "INTERNAL_ERROR", "internal server error")
}
