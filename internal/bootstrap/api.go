package bootstrap

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	httpadapter "github.com/lathief/Antriaga/internal/adapters/inbound/http"
	"github.com/lathief/Antriaga/internal/platform/config"
	"github.com/lathief/Antriaga/internal/platform/logger"
)

// RunAPI wires and runs the Antriaga API process until ctx is cancelled.
func RunAPI(ctx context.Context) error {
	cfg, err := config.LoadAPIFromEnv()
	if err != nil {
		return err
	}

	instanceID := newInstanceID()
	log := logger.New(logger.Options{
		Service:         cfg.AppName,
		Component:       "api",
		Environment:     cfg.AppEnv,
		Version:         cfg.Version,
		InstanceID:      instanceID,
		Level:           cfg.LogLevel,
		IncludeSource:   cfg.LogIncludeSource,
		MaxMessageBytes: cfg.LogMaxMessageBytes,
	})

	app := httpadapter.NewRouter(cfg, log)

	errCh := make(chan error, 1)
	go func() {
		log.Info("api server starting",
			slog.String("event", logger.EventComponentStarted),
			slog.String("http_addr", cfg.HTTPAddr),
		)
		errCh <- app.Listen(cfg.HTTPAddr, fiber.ListenConfig{
			DisableStartupMessage: true,
		})
	}()

	select {
	case err := <-errCh:
		if err != nil {
			return err
		}
		return nil
	case <-ctx.Done():
		log.Info("api server stopping", slog.String("event", logger.EventComponentStopping))
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := app.ShutdownWithContext(shutdownCtx); err != nil && !errors.Is(err, context.Canceled) {
			return err
		}
		log.Info("api server stopped", slog.String("event", logger.EventComponentStopped))
		return nil
	}
}

func newInstanceID() string {
	host, err := os.Hostname()
	if err != nil || host == "" {
		host = "unknown"
	}
	id, err := uuid.NewV7()
	if err != nil {
		return host + "-" + uuid.NewString()
	}
	return host + "-" + id.String()
}
