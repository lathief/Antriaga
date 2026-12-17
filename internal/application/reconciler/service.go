package reconciler

import (
	"context"
	"log/slog"
	"time"

	"github.com/lathief/Antriaga/internal/application/ports"
	"github.com/lathief/Antriaga/internal/platform/logger"
)

// Config configures the queued-job stream reconciler loop (§29.4).
type Config struct {
	PollInterval time.Duration
	BatchSize    int
}

// Service reconciles queued jobs whose published Redis Stream entry is confirmed missing (§29.4).
type Service struct {
	store  ports.ReconcilerStore
	stream ports.StreamMaintenance
	idGen  ports.IDGenerator
	log    *slog.Logger
	config Config

	cursor string
}

// NewService creates a new queued-job reconciler service.
func NewService(
	store ports.ReconcilerStore,
	stream ports.StreamMaintenance,
	idGen ports.IDGenerator,
	log *slog.Logger,
	cfg Config,
) *Service {
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = 30 * time.Second
	}
	if cfg.BatchSize <= 0 {
		cfg.BatchSize = 100
	}
	if log == nil {
		log = slog.Default()
	}
	return &Service{
		store:  store,
		stream: stream,
		idGen:  idGen,
		log:    log,
		config: cfg,
	}
}

// Run executes the reconciler scan loop until ctx is cancelled.
func (s *Service) Run(ctx context.Context) error {
	ticker := time.NewTicker(s.config.PollInterval)
	defer ticker.Stop()

	for {
		if _, err := s.RunOnce(ctx); err != nil && ctx.Err() == nil {
			s.log.WarnContext(ctx, "reconciler cycle failed",
				slog.String("error_code", "RECONCILER_CYCLE_FAILED"),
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

// RunOnce scans one bounded cursor batch of queued jobs and republishes confirmed-missing entries (§29.4).
func (s *Service) RunOnce(ctx context.Context) (int, error) {
	candidates, err := s.store.ListQueuedBatch(ctx, s.cursor, s.config.BatchSize)
	if err != nil {
		return 0, err
	}
	if len(candidates) == 0 {
		s.cursor = ""
		return 0, nil
	}

	republished := 0
	for _, c := range candidates {
		if ctx.Err() != nil {
			return republished, ctx.Err()
		}
		s.cursor = c.JobID

		if !c.OutboxFound {
			s.log.WarnContext(ctx, "queued job missing outbox row for active generation",
				slog.String("event", logger.EventReconcilerInvariantViolated),
				slog.String("job_id", c.JobID),
				slog.String("queue", c.Queue),
				slog.Int64("enqueue_seq", c.EnqueueSeq),
				slog.String("reason", "missing_outbox"),
			)
			continue
		}

		if c.OutboxStatus == "pending" || c.OutboxStatus == "publishing" {
			// Dispatcher owns publish or lease reclaim (§29.4).
			continue
		}

		if c.OutboxStatus == "published" && c.PublishedStreamID == "" {
			s.log.WarnContext(ctx, "published outbox row missing stream id",
				slog.String("event", logger.EventReconcilerInvariantViolated),
				slog.String("job_id", c.JobID),
				slog.String("queue", c.Queue),
				slog.Int64("enqueue_seq", c.EnqueueSeq),
				slog.String("reason", "published_without_stream_id"),
			)
			continue
		}

		if c.OutboxStatus != "published" {
			continue
		}

		// Probe Redis primary outside MySQL transaction (§29.4 step 2).
		msg, exists, err := s.stream.ProbeEntry(ctx, c.Queue, c.PublishedStreamID)
		if err != nil {
			// Broker error/timeout is never proof of loss.
			s.log.WarnContext(ctx, "reconciler Redis probe failed; skipping",
				slog.String("job_id", c.JobID),
				slog.String("queue", c.Queue),
				slog.String("stream_id", c.PublishedStreamID),
				slog.String("error", err.Error()),
			)
			continue
		}

		confirmedMissing := false
		probeResult := "missing"
		if !exists {
			confirmedMissing = true
		} else {
			env, decErr := ports.DecodeStreamEnvelope(c.Queue, msg.Values)
			if decErr != nil {
				// Unverifiable envelope is not treated as confirmed loss (§29.4 step 2).
				s.log.WarnContext(ctx, "reconciler encountered unverifiable stream envelope; skipping",
					slog.String("event", logger.EventRedisEnvelopeInvalid),
					slog.String("job_id", c.JobID),
					slog.String("queue", c.Queue),
					slog.String("stream_id", c.PublishedStreamID),
				)
				continue
			}
			if env.JobID != c.JobID || env.EnqueueSeq != c.EnqueueSeq {
				// Stream ID reused by a different event -> original publish confirmed lost.
				confirmedMissing = true
				probeResult = "id_reused_mismatch"
			}
		}

		if !confirmedMissing {
			continue
		}

		res, err := s.store.RepublishMissingQueued(ctx, c.JobID, c.EnqueueSeq, c.PublishedStreamID, s.idGen.NewID)
		if err != nil {
			s.log.WarnContext(ctx, "reconciler republish commit failed",
				slog.String("event", logger.EventDBCommitFailed),
				slog.String("job_id", c.JobID),
				slog.String("queue", c.Queue),
				slog.String("error", err.Error()),
			)
			continue
		}
		if res.Outcome == ports.ReconcileOutcomeRepublished {
			republished++
			s.log.InfoContext(ctx, "reconciler republished missing queued job",
				slog.String("event", logger.EventReconcilerJobRepublished),
				slog.String("job_id", res.JobID),
				slog.String("queue", res.Queue),
				slog.String("type", res.Type),
				slog.Int64("old_enqueue_seq", c.EnqueueSeq),
				slog.Int64("new_enqueue_seq", res.NewEnqueueSeq),
				slog.String("missing_stream_id", c.PublishedStreamID),
				slog.String("probe_result", probeResult),
			)
		}
	}

	if len(candidates) < s.config.BatchSize {
		s.cursor = ""
	}
	return republished, nil
}
