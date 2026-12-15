package dispatcher

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/lathief/Antriaga/internal/application/ports"
	"github.com/lathief/Antriaga/internal/domain"
	"github.com/lathief/Antriaga/internal/platform/logger"
)

// Config controls outbox dispatcher polling and lease timing (§9.1).
type Config struct {
	Owner          string
	PollInterval   time.Duration
	LeaseTTL       time.Duration
	PublishTimeout time.Duration
	Queues         []string
}

// MetricsObserver is an optional narrow sink for dispatcher metrics.
type MetricsObserver interface {
	IncPublishError()
	SetOutboxStats(stats ports.OutboxStats, queues []string)
	SetQueueDepth(queue string, depth int64)
}

// Service polls MySQL outbox_events and publishes ready jobs to Redis Streams (§9.1).
type Service struct {
	store     ports.OutboxStore
	publisher ports.StreamPublisher
	ids       ports.IDGenerator
	log       *slog.Logger
	metrics   MetricsObserver
	cfg       Config
}

// NewService creates a new outbox dispatcher Service.
func NewService(
	store ports.OutboxStore,
	publisher ports.StreamPublisher,
	ids ports.IDGenerator,
	log *slog.Logger,
	metrics MetricsObserver,
	cfg Config,
) *Service {
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = 500 * time.Millisecond
	}
	if cfg.LeaseTTL <= 0 {
		cfg.LeaseTTL = 30 * time.Second
	}
	if cfg.PublishTimeout <= 0 || cfg.PublishTimeout >= cfg.LeaseTTL {
		cfg.PublishTimeout = 5 * time.Second
	}
	return &Service{
		store:     store,
		publisher: publisher,
		ids:       ids,
		log:       log,
		metrics:   metrics,
		cfg:       cfg,
	}
}

// DispatchOne claims and publishes at most one eligible outbox event (§9.1).
// Returns (true, nil) when an event was processed, (false, nil) when no event was due.
func (s *Service) DispatchOne(ctx context.Context) (bool, error) {
	leaseToken, err := s.ids.NewID()
	if err != nil {
		return false, err
	}

	claim, err := s.store.ClaimNext(ctx, s.cfg.Owner, leaseToken, s.cfg.LeaseTTL)
	if err != nil {
		return false, err
	}
	if claim == nil {
		return false, nil
	}

	s.log.DebugContext(ctx, "Outbox event claimed",
		slog.String("event", logger.EventOutboxClaimed),
		slog.String("event_id", claim.EventID),
		slog.String("job_id", claim.JobID),
		slog.String("queue", claim.Queue),
		slog.Int64("enqueue_seq", claim.EnqueueSeq),
		slog.Int("publish_attempts", claim.PublishAttempts),
	)

	pubCtx, cancel := context.WithTimeout(ctx, s.cfg.PublishTimeout)
	streamID, pubErr := s.publisher.Publish(pubCtx, claim.Queue, ports.StreamEnvelope{
		EventID:       claim.EventID,
		JobID:         claim.JobID,
		Queue:         claim.Queue,
		EnqueueSeq:    claim.EnqueueSeq,
		SchemaVersion: ports.StreamSchemaVersionV1,
	})
	cancel()

	if pubErr != nil {
		if s.metrics != nil {
			s.metrics.IncPublishError()
		}
		backoff := domain.PublishBackoff(claim.PublishAttempts)
		retryErr := s.store.MarkRetry(ctx, claim.EventID, claim.LeaseToken, backoff, "REDIS_UNAVAILABLE")
		if errors.Is(retryErr, domain.ErrOutboxLeaseLost) {
			s.log.WarnContext(ctx, "Outbox lease lost while scheduling publish retry",
				slog.String("event", logger.EventOutboxLeaseLost),
				slog.String("event_id", claim.EventID),
				slog.String("job_id", claim.JobID),
				slog.String("queue", claim.Queue),
				slog.Int64("enqueue_seq", claim.EnqueueSeq),
			)
			return true, nil
		}
		if retryErr != nil {
			s.log.ErrorContext(ctx, "Failed to mark outbox retry after publish error",
				slog.String("event", logger.EventDBCommitFailed),
				slog.String("event_id", claim.EventID),
				slog.String("job_id", claim.JobID),
				slog.String("error_code", "OUTBOX_RETRY_MARK_FAILED"),
			)
			return true, retryErr
		}
		s.log.WarnContext(ctx, "Outbox publish failed; retry pending",
			slog.String("event", logger.EventOutboxPublishFailed),
			slog.String("event_id", claim.EventID),
			slog.String("job_id", claim.JobID),
			slog.String("queue", claim.Queue),
			slog.Int64("enqueue_seq", claim.EnqueueSeq),
			slog.Int("publish_attempts", claim.PublishAttempts),
			slog.String("error_code", "REDIS_UNAVAILABLE"),
			slog.String("error_kind", "infrastructure"),
		)
		return true, nil
	}

	markErr := s.store.MarkPublished(ctx, claim.EventID, claim.LeaseToken, streamID)
	if errors.Is(markErr, domain.ErrOutboxLeaseLost) {
		s.log.WarnContext(ctx, "Outbox lease lost while marking published",
			slog.String("event", logger.EventOutboxLeaseLost),
			slog.String("event_id", claim.EventID),
			slog.String("job_id", claim.JobID),
			slog.String("queue", claim.Queue),
			slog.Int64("enqueue_seq", claim.EnqueueSeq),
			slog.String("stream_id", streamID),
		)
		return true, nil
	}
	if markErr != nil {
		// Never emit outbox.published if DB finalization commit failed (§9.1, §16.3).
		s.log.ErrorContext(ctx, "Outbox mark published failed after XADD",
			slog.String("event", logger.EventOutboxMarkFailed),
			slog.String("event_id", claim.EventID),
			slog.String("job_id", claim.JobID),
			slog.String("queue", claim.Queue),
			slog.Int64("enqueue_seq", claim.EnqueueSeq),
			slog.String("stream_id", streamID),
			slog.String("error_code", "OUTBOX_MARK_PUBLISHED_FAILED"),
		)
		return true, markErr
	}

	s.log.InfoContext(ctx, "Outbox message published",
		slog.String("event", logger.EventOutboxPublished),
		slog.String("event_id", claim.EventID),
		slog.String("job_id", claim.JobID),
		slog.String("queue", claim.Queue),
		slog.Int64("enqueue_seq", claim.EnqueueSeq),
		slog.String("stream_id", streamID),
	)
	return true, nil
}

// ObserveMetrics refreshes low-cardinality outbox and queue-depth gauges (§16.10).
func (s *Service) ObserveMetrics(ctx context.Context) {
	if s.metrics == nil {
		return
	}
	if stats, err := s.store.ObserveStats(ctx); err == nil {
		s.metrics.SetOutboxStats(stats, s.cfg.Queues)
	}
	for _, q := range s.cfg.Queues {
		if depth, err := s.publisher.StreamLen(ctx, q); err == nil {
			s.metrics.SetQueueDepth(q, depth)
		}
	}
}

// Run polls and drains due outbox rows until ctx is cancelled.
func (s *Service) Run(ctx context.Context) error {
	ticker := time.NewTicker(s.cfg.PollInterval)
	defer ticker.Stop()

	metricsTicker := time.NewTicker(5 * time.Second)
	defer metricsTicker.Stop()

	s.ObserveMetrics(ctx)

	for {
		// Drain immediately while work is available before sleeping for PollInterval.
		for {
			if ctx.Err() != nil {
				return nil
			}
			processed, err := s.DispatchOne(ctx)
			if err != nil {
				if ctx.Err() != nil {
					return nil
				}
				s.log.ErrorContext(ctx, "Dispatcher iteration failed",
					slog.String("event", logger.EventDBCommitFailed),
					slog.String("error_code", "DISPATCHER_ITERATION_FAILED"),
				)
				break
			}
			if !processed {
				break
			}
		}

		select {
		case <-ctx.Done():
			return nil
		case <-metricsTicker.C:
			s.ObserveMetrics(ctx)
		case <-ticker.C:
		}
	}
}
