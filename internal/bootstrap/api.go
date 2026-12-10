package bootstrap

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"os"
	"sync/atomic"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	httpadapter "github.com/lathief/Antriaga/internal/adapters/inbound/http"
	"github.com/lathief/Antriaga/internal/adapters/inbound/http/handlers"
	"github.com/lathief/Antriaga/internal/adapters/outbound/mysql"
	"github.com/lathief/Antriaga/internal/adapters/outbound/system"
	"github.com/lathief/Antriaga/internal/application/authentication"
	"github.com/lathief/Antriaga/internal/application/capacity"
	"github.com/lathief/Antriaga/internal/application/jobs"
	"github.com/lathief/Antriaga/internal/domain"
	"github.com/lathief/Antriaga/internal/platform/config"
	"github.com/lathief/Antriaga/internal/platform/credentials"
	"github.com/lathief/Antriaga/internal/platform/logger"
	"github.com/lathief/Antriaga/internal/platform/metrics"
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

	if cfg.MySQLDSN == "" {
		return errors.New("config: MYSQL_DSN is required to start api")
	}
	if len(cfg.AuthKeyPepper) < 32 {
		return errors.New("config: AUTH_KEY_PEPPER_B64 is required to start api")
	}

	db, err := mysql.Open(ctx, mysql.PoolConfig{
		DSN:             cfg.MySQLDSN,
		MaxOpenConns:    cfg.MySQLMaxOpenConns,
		MaxIdleConns:    cfg.MySQLMaxIdleConns,
		ConnMaxLifetime: cfg.MySQLConnMaxLifetime,
	})
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	clk := system.RealClock{}
	ids := system.UUIDv7Generator{}
	reg := domain.NewCoreMVPRegistry()
	apiMetrics := metrics.NewAPIMetrics()

	authSvc, err := authentication.NewService(
		mysql.NewAPIKeyRepository(db),
		credentials.Service{},
		clk,
		log,
		authentication.Config{
			Pepper:              cfg.AuthKeyPepper,
			ExpectedEnvironment: cfg.APIKeyEnvironment,
			MaxKeyLength:        cfg.AuthMaxAPIKeyLength,
		},
	)
	if err != nil {
		return err
	}

	jobRepo := mysql.NewJobRepository(db)
	outboxRepo := mysql.NewOutboxRepository(db)
	attemptRepo := mysql.NewAttemptRepository(db)

	createSvc := jobs.NewCreateService(
		mysql.NewCreateJobUnitOfWork(db),
		jobRepo,
		outboxRepo,
		ids,
		reg,
		log,
		jobs.CreateConfig{
			DefaultPayloadVersion:   domain.DefaultPayloadVer,
			DefaultMaxAttempts:      cfg.JobDefaultMaxAttempts,
			MaxOutstandingPerClient: cfg.MaxOutstandingPerClient,
			OutstandingHighWater:    cfg.OutstandingHighWater,
			OutboxHighWater:         cfg.OutboxHighWater,
		},
	)
	querySvc := jobs.NewQueryService(jobRepo, attemptRepo, reg)

	var draining atomic.Bool
	readiness := handlers.ReadinessChecker{
		MySQLPing: func(pCtx context.Context) error { return db.PingContext(pCtx) },
		RedisPing: makeRedisTCPProbe(cfg.RedisAddr),
		Draining:  &draining,
	}

	app := httpadapter.NewRouter(cfg, log, httpadapter.RouterDeps{
		Auth:           authSvc,
		PreAuthLimiter: capacity.NewLocalTokenBucketLimiter(cfg.PreAuthRateLimitPerIP, cfg.RateLimitMaxClients, clk),
		ClientLimiter:  capacity.NewLocalTokenBucketLimiter(cfg.RateLimitPerClientRPS, cfg.RateLimitMaxClients, clk),
		JobCreator:     createSvc,
		JobQuerier:     querySvc,
		Readiness:      readiness,
		Metrics:        apiMetrics,
	})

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
		return err
	case <-ctx.Done():
		draining.Store(true)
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

func makeRedisTCPProbe(addr string) func(context.Context) error {
	if addr == "" {
		return nil
	}
	return func(ctx context.Context) error {
		d := net.Dialer{Timeout: 1 * time.Second}
		conn, err := d.DialContext(ctx, "tcp", addr)
		if err != nil {
			return err
		}
		return conn.Close()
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
