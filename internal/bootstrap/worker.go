package bootstrap

import (
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/lathief/Antriaga/internal/adapters/outbound/handlers"
	"github.com/lathief/Antriaga/internal/adapters/outbound/mysql"
	"github.com/lathief/Antriaga/internal/adapters/outbound/redisstreams"
	"github.com/lathief/Antriaga/internal/adapters/outbound/system"
	"github.com/lathief/Antriaga/internal/application/worker"
	"github.com/lathief/Antriaga/internal/domain"
	"github.com/lathief/Antriaga/internal/platform/config"
	"github.com/lathief/Antriaga/internal/platform/logger"
	"github.com/lathief/Antriaga/internal/platform/metrics"
)

type workerMetricsAdapter struct {
	m *metrics.WorkerMetrics
}

func (a workerMetricsAdapter) IncCompleted(jobType, queue string) {
	a.m.JobsCompleted.WithLabelValues(jobType, queue).Inc()
}
func (a workerMetricsAdapter) IncDead(jobType, queue, reason string) {
	a.m.JobsDead.WithLabelValues(jobType, queue, reason).Inc()
}
func (a workerMetricsAdapter) IncRetried(jobType, queue string) {
	a.m.JobsRetried.WithLabelValues(jobType, queue).Inc()
}
func (a workerMetricsAdapter) AddInflight(queue string, delta float64) {
	a.m.WorkerInflight.WithLabelValues(queue).Add(delta)
}
func (a workerMetricsAdapter) SetAvailableSlots(n float64) {
	a.m.AvailableSlots.Set(n)
}
func (a workerMetricsAdapter) IncLeaseLost(queue string) {
	a.m.LeaseLost.WithLabelValues(queue).Inc()
}
func (a workerMetricsAdapter) IncPELUndecodable(queue string) {
	a.m.PELUndecodable.WithLabelValues(queue).Inc()
}
func (a workerMetricsAdapter) IncAckError(queue string) {
	a.m.RedisAckErrors.WithLabelValues(queue).Inc()
}
func (a workerMetricsAdapter) IncDBCommitError(component string) {
	a.m.DBCommitErrors.WithLabelValues(component).Inc()
}

// RunWorker wires and runs the Antriaga worker process until ctx is cancelled (§9.2, §18.1, §28.1).
func RunWorker(ctx context.Context) error {
	cfg, err := config.LoadWorkerFromEnv()
	if err != nil {
		return err
	}

	instanceID := newInstanceID()
	log := logger.New(logger.Options{
		Service:         cfg.AppName,
		Component:       "worker",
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

	httpClient := &http.Client{
		Timeout: 15 * time.Second,
	}

	handlerReg := worker.NewHandlerRegistry()
	handlerReg.Register(domain.JobTypeEmailSend, 1, handlers.NewEmailHandler(cfg.MockMailerURL, httpClient))
	handlerReg.Register(domain.JobTypeWebhookDeliver, 1, handlers.NewWebhookHandler(cfg.MockWebhookURL, cfg.MockWebhookSigningSecret, httpClient))

	workerMetrics := metrics.NewWorkerMetrics()
	svc := worker.NewService(
		rdb,
		mysql.NewJobExecutionStore(db),
		handlerReg,
		system.UUIDv7Generator{},
		log,
		workerMetricsAdapter{m: workerMetrics},
		worker.Config{
			WorkerID:          instanceID,
			Queues:            CoreMVPQueues,
			Concurrency:       cfg.WorkerConcurrency,
			ConsumeBatchMax:   cfg.RedisConsumeBatchMax,
			ReadBlockDuration: 2 * time.Second,
			ExecutionTimeout:  cfg.JobExecutionTimeout,
			LeaseTTL:          cfg.JobLeaseTTL,
			HeartbeatInterval: cfg.JobHeartbeatInterval,
			ShutdownGrace:     cfg.WorkerShutdownGrace,
			RetryPolicy: domain.RetryPolicy{
				BaseDelay:     cfg.RetryBaseDelay,
				MaxDelay:      cfg.RetryMaxDelay,
				JitterPercent: cfg.RetryJitterPercent,
				RandFloat64:   rand.Float64,
			},
		},
	)

	var draining atomic.Bool
	obsSrv := startOpsServer(cfg.MetricsAddr, workerMetrics.Handler(),
		func(pCtx context.Context) error { return db.PingContext(pCtx) },
		func(pCtx context.Context) error { return rdb.Ping(pCtx) },
		&draining,
	)

	err = svc.Run(ctx)
	draining.Store(true)

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if sErr := obsSrv.Shutdown(shutdownCtx); sErr != nil && !errors.Is(sErr, http.ErrServerClosed) {
		log.Warn("worker metrics server shutdown error", slog.String("error_code", "METRICS_SHUTDOWN_ERROR"))
	}
	return err
}
