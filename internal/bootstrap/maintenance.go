package bootstrap

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lathief/Antriaga/internal/adapters/outbound/mysql"
	"github.com/lathief/Antriaga/internal/adapters/outbound/redisstreams"
	"github.com/lathief/Antriaga/internal/adapters/outbound/system"
	"github.com/lathief/Antriaga/internal/application/dispatcher"
	"github.com/lathief/Antriaga/internal/application/ports"
	"github.com/lathief/Antriaga/internal/application/reaper"
	"github.com/lathief/Antriaga/internal/application/reconciler"
	"github.com/lathief/Antriaga/internal/application/scheduler"
	"github.com/lathief/Antriaga/internal/domain"
	"github.com/lathief/Antriaga/internal/platform/config"
	"github.com/lathief/Antriaga/internal/platform/logger"
	"github.com/lathief/Antriaga/internal/platform/metrics"
)

// CoreMVPQueues lists the static Core MVP queues served by maintenance and worker processes (§10.1).
var CoreMVPQueues = []string{domain.QueueEmail, domain.QueueWebhook}

type dispatcherMetricsAdapter struct {
	m *metrics.MaintenanceMetrics
}

func (a dispatcherMetricsAdapter) IncPublishError() {
	a.m.RedisPublishErrors.Inc()
}

func (a dispatcherMetricsAdapter) SetOutboxStats(stats ports.OutboxStats, queues []string) {
	for _, q := range queues {
		a.m.OutboxPending.WithLabelValues(q).Set(float64(stats.PendingByQueue[q]))
	}
	a.m.OutboxOldestPendingSeconds.Set(stats.OldestPendingSeconds)
}

func (a dispatcherMetricsAdapter) SetQueueDepth(queue string, depth int64) {
	a.m.QueueDepth.WithLabelValues(queue).Set(float64(depth))
}

type reaperMetricsAdapter struct {
	m *metrics.MaintenanceMetrics
}

func (a reaperMetricsAdapter) IncPELUndecodable(queue string) {
	a.m.PELUndecodable.WithLabelValues(queue).Inc()
}

// RunMaintenance runs the Antriaga maintenance process (dispatcher in M2; scheduler + reaper added in M3).
func RunMaintenance(ctx context.Context) error {
	cfg, err := config.LoadMaintenanceFromEnv()
	if err != nil {
		return err
	}

	instanceID := newInstanceID()
	baseLog := logger.New(logger.Options{
		Service:         cfg.AppName,
		Component:       "maintenance",
		Environment:     cfg.AppEnv,
		Version:         cfg.Version,
		InstanceID:      instanceID,
		Level:           cfg.LogLevel,
		IncludeSource:   cfg.LogIncludeSource,
		MaxMessageBytes: cfg.LogMaxMessageBytes,
	})
	dispLog := logger.New(logger.Options{
		Service:         cfg.AppName,
		Component:       "dispatcher",
		Environment:     cfg.AppEnv,
		Version:         cfg.Version,
		InstanceID:      instanceID,
		Level:           cfg.LogLevel,
		IncludeSource:   cfg.LogIncludeSource,
		MaxMessageBytes: cfg.LogMaxMessageBytes,
	})
	schedLog := logger.New(logger.Options{
		Service:         cfg.AppName,
		Component:       "scheduler",
		Environment:     cfg.AppEnv,
		Version:         cfg.Version,
		InstanceID:      instanceID,
		Level:           cfg.LogLevel,
		IncludeSource:   cfg.LogIncludeSource,
		MaxMessageBytes: cfg.LogMaxMessageBytes,
	})
	reaperLog := logger.New(logger.Options{
		Service:         cfg.AppName,
		Component:       "reaper",
		Environment:     cfg.AppEnv,
		Version:         cfg.Version,
		InstanceID:      instanceID,
		Level:           cfg.LogLevel,
		IncludeSource:   cfg.LogIncludeSource,
		MaxMessageBytes: cfg.LogMaxMessageBytes,
	})
	reconLog := logger.New(logger.Options{
		Service:         cfg.AppName,
		Component:       "reconciler",
		Environment:     cfg.AppEnv,
		Version:         cfg.Version,
		InstanceID:      instanceID,
		Level:           cfg.LogLevel,
		IncludeSource:   cfg.LogIncludeSource,
		MaxMessageBytes: cfg.LogMaxMessageBytes,
	})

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

	rdb := redisstreams.New(redisstreams.Config{
		Addr:          cfg.RedisAddr,
		Password:      cfg.RedisPassword,
		DB:            cfg.RedisDB,
		ConsumerGroup: cfg.RedisConsumerGroup,
		StreamPrefix:  cfg.RedisStreamPrefix,
	})
	defer func() { _ = rdb.Close() }()

	// Best-effort initial group setup; runtime NOGROUP recovery protects against later Redis resets.
	if err := rdb.EnsureGroups(ctx, CoreMVPQueues); err != nil {
		baseLog.WarnContext(ctx, "Initial Redis group setup failed; will retry at runtime",
			slog.String("error_code", "REDIS_GROUP_INIT_FAILED"),
		)
	}

	maintMetrics := metrics.NewMaintenanceMetrics()
	outboxStore := mysql.NewOutboxStore(db)
	maintStore := mysql.NewMaintenanceStore(db)
	idGen := system.UUIDv7Generator{}

	dispSvc := dispatcher.NewService(
		outboxStore,
		rdb,
		idGen,
		dispLog,
		dispatcherMetricsAdapter{m: maintMetrics},
		dispatcher.Config{
			Owner:          instanceID,
			PollInterval:   cfg.DispatcherInterval,
			LeaseTTL:       cfg.OutboxLeaseTTL,
			PublishTimeout: cfg.OutboxPublishTimeout,
			Queues:         CoreMVPQueues,
		},
	)
	schedSvc := scheduler.NewService(
		maintStore,
		idGen,
		schedLog,
		scheduler.Config{
			PollInterval: cfg.SchedulerInterval,
			BatchSize:    100,
		},
	)
	reaperSvc := reaper.NewService(
		maintStore,
		rdb,
		idGen,
		reaperLog,
		reaperMetricsAdapter{m: maintMetrics},
		reaper.Config{
			ConsumerID:   "reaper-" + instanceID,
			PollInterval: cfg.ReaperInterval,
			MinIdle:      cfg.ReaperMinIdle,
			ConsumerIdle: cfg.ReaperConsumerIdle,
			BatchSize:    100,
			Queues:       CoreMVPQueues,
		},
	)
	reconSvc := reconciler.NewService(
		maintStore,
		rdb,
		idGen,
		reconLog,
		reconciler.Config{
			PollInterval: cfg.ReconcilerInterval,
			BatchSize:    100,
		},
	)

	var draining atomic.Bool
	obsSrv := startOpsServer(cfg.MetricsAddr, maintMetrics.Handler(),
		func(pCtx context.Context) error { return db.PingContext(pCtx) },
		func(pCtx context.Context) error { return rdb.Ping(pCtx) },
		&draining,
	)

	baseLog.Info("maintenance process starting",
		slog.String("event", logger.EventComponentStarted),
		slog.String("metrics_addr", cfg.MetricsAddr),
	)

	var wg sync.WaitGroup
	wg.Add(4)
	go func() {
		defer wg.Done()
		_ = dispSvc.Run(ctx)
	}()
	go func() {
		defer wg.Done()
		_ = schedSvc.Run(ctx)
	}()
	go func() {
		defer wg.Done()
		_ = reaperSvc.Run(ctx)
	}()
	go func() {
		defer wg.Done()
		_ = reconSvc.Run(ctx)
	}()

	<-ctx.Done()
	draining.Store(true)
	startStop := time.Now()
	baseLog.Info("maintenance process stopping", slog.String("event", logger.EventComponentStopping))

	wg.Wait()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := obsSrv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		baseLog.Warn("metrics server shutdown error", slog.String("error_code", "METRICS_SHUTDOWN_ERROR"))
	}

	baseLog.Info("maintenance process stopped",
		slog.String("event", logger.EventComponentStopped),
		slog.Int64("shutdown_duration_ms", time.Since(startStop).Milliseconds()),
	)
	return nil
}

// startOpsServer exposes /metrics, /health/live, and /health/ready on METRICS_ADDR for worker and maintenance.
func startOpsServer(
	addr string,
	metricsHandler http.Handler,
	mysqlPing func(context.Context) error,
	redisPing func(context.Context) error,
	draining *atomic.Bool,
) *http.Server {
	mux := http.NewServeMux()
	mux.Handle("/metrics", metricsHandler)
	mux.HandleFunc("/health/live", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})
	mux.HandleFunc("/health/ready", func(w http.ResponseWriter, r *http.Request) {
		pCtx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()

		status := http.StatusOK
		overall := "ok"
		mysqlState := "ok"
		redisState := "ok"

		if draining != nil && draining.Load() {
			status = http.StatusServiceUnavailable
			overall = "unavailable"
		}
		if mysqlPing != nil {
			if err := mysqlPing(pCtx); err != nil {
				status = http.StatusServiceUnavailable
				overall = "unavailable"
				mysqlState = "unavailable"
			}
		}
		if redisPing != nil {
			if err := redisPing(pCtx); err != nil {
				status = http.StatusServiceUnavailable
				overall = "unavailable"
				redisState = "unavailable"
			}
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": overall,
			"dependencies": map[string]string{
				"mysql": mysqlState,
				"redis": redisState,
			},
		})
	})

	srv := &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		_ = srv.ListenAndServe()
	}()
	return srv
}
