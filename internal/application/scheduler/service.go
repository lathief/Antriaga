package scheduler

import (
	"context"
	"log/slog"
	"time"

	"github.com/lathief/Antriaga/internal/application/ports"
	"github.com/lathief/Antriaga/internal/platform/logger"
)

// Config configures the scheduler polling loop (§9.3).
type Config struct {
	PollInterval time.Duration
	BatchSize    int
}

// Service promotes due scheduled and retrying jobs to queued atomically with outbox creation (§9.3).
type Service struct {
	store  ports.SchedulerStore
	idGen  ports.IDGenerator
	log    *slog.Logger
	config Config
}

// NewService creates a scheduler service.
func NewService(store ports.SchedulerStore, idGen ports.IDGenerator, log *slog.Logger, cfg Config) *Service {
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = time.Second
	}
	if cfg.BatchSize <= 0 {
		cfg.BatchSize = 100
	}
	if log == nil {
		log = slog.Default()
	}
	return &Service{
		store:  store,
		idGen:  idGen,
		log:    log,
		config: cfg,
	}
}

// Run polls for due scheduled/retrying jobs until ctx is cancelled.
func (s *Service) Run(ctx context.Context) error {
	ticker := time.NewTicker(s.config.PollInterval)
	defer ticker.Stop()

	for {
		if _, err := s.RunOnce(ctx); err != nil && ctx.Err() == nil {
			s.log.WarnContext(ctx, "scheduler cycle failed",
				slog.String("error_code", "SCHEDULER_CYCLE_FAILED"),
				slog.String("error", err.Error()),
			)
		}

		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

// RunOnce drains due jobs in bounded batches and logs each released job after DB commit.
func (s *Service) RunOnce(ctx context.Context) (int, error) {
	total := 0
	for range 10 {
		if ctx.Err() != nil {
			return total, ctx.Err()
		}
		released, err := s.store.ReleaseDueJobs(ctx, s.config.BatchSize, s.idGen.NewID)
		if err != nil {
			return total, err
		}
		for _, job := range released {
			s.log.InfoContext(ctx, "scheduled job released to outbox",
				slog.String("event", logger.EventSchedulerJobReleased),
				slog.String("job_id", job.JobID),
				slog.String("queue", job.Queue),
				slog.String("type", job.Type),
				slog.String("previous_status", string(job.PreviousStatus)),
				slog.Int64("enqueue_seq", job.EnqueueSeq),
				slog.String("outbox_id", job.OutboxID),
			)
		}
		total += len(released)
		if len(released) < s.config.BatchSize {
			break
		}
	}
	return total, nil
}
