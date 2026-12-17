package reaper

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/lathief/Antriaga/internal/application/ports"
	"github.com/lathief/Antriaga/internal/domain"
	"github.com/lathief/Antriaga/internal/platform/logger"
)

// Metrics records low-cardinality reaper observations (§16.10, §29.2).
type Metrics interface {
	IncPELUndecodable(queue string)
}

// Config configures the PEL crash-recovery reaper loop (§9.5, §29.2).
type Config struct {
	ConsumerID   string
	PollInterval time.Duration
	MinIdle      time.Duration
	ConsumerIdle time.Duration
	BatchSize    int64
	Queues       []string
}

type backoffState struct {
	attempts int
	until    time.Time
}

// Service implements DB-leased, Redis-owned PEL recovery (§9.5, §29.2).
type Service struct {
	store   ports.ReaperStore
	stream  ports.StreamMaintenance
	idGen   ports.IDGenerator
	log     *slog.Logger
	metrics Metrics
	config  Config

	mu          sync.Mutex
	undecodable map[string]backoffState
	nowFunc     func() time.Time
}

// NewService creates a new PEL reaper service.
func NewService(
	store ports.ReaperStore,
	stream ports.StreamMaintenance,
	idGen ports.IDGenerator,
	log *slog.Logger,
	m Metrics,
	cfg Config,
) *Service {
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = 15 * time.Second
	}
	if cfg.MinIdle <= 0 {
		cfg.MinIdle = 120 * time.Second
	}
	if cfg.BatchSize <= 0 {
		cfg.BatchSize = 100
	}
	if log == nil {
		log = slog.Default()
	}
	return &Service{
		store:       store,
		stream:      stream,
		idGen:       idGen,
		log:         log,
		metrics:     m,
		config:      cfg,
		undecodable: make(map[string]backoffState),
		nowFunc:     time.Now,
	}
}

// Run executes the reaper scan loop until ctx is cancelled.
func (s *Service) Run(ctx context.Context) error {
	ticker := time.NewTicker(s.config.PollInterval)
	defer ticker.Stop()

	for {
		if err := s.RunOnce(ctx); err != nil && ctx.Err() == nil {
			s.log.WarnContext(ctx, "reaper cycle failed",
				slog.String("error_code", "REAPER_CYCLE_FAILED"),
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

// RunOnce scans idle PEL entries across configured queues and cleans up idle zero-pending consumers.
func (s *Service) RunOnce(ctx context.Context) error {
	for _, queue := range s.config.Queues {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := s.scanQueue(ctx, queue); err != nil {
			return err
		}
		s.cleanupIdleConsumers(ctx, queue)
	}
	return nil
}

func (s *Service) scanQueue(ctx context.Context, queue string) error {
	entries, err := s.stream.PendingEntries(ctx, queue, s.config.MinIdle, s.config.BatchSize)
	if err != nil {
		return err
	}

	for _, entry := range entries {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if entry.Idle < s.config.MinIdle {
			continue
		}
		if s.isBackedOff(queue, entry.StreamID) {
			continue
		}

		// Read-only XRANGE probe to inspect job_id and enqueue_seq before transferring PEL ownership.
		msg, exists, err := s.stream.ProbeEntry(ctx, queue, entry.StreamID)
		if err != nil {
			s.log.WarnContext(ctx, "reaper stream probe failed",
				slog.String("queue", queue),
				slog.String("stream_id", entry.StreamID),
				slog.String("error", err.Error()),
			)
			continue
		}
		if !exists {
			// Stream entry was trimmed/deleted while still in PEL; XACK cleans the orphan PEL entry.
			if ackErr := s.stream.Ack(ctx, queue, entry.StreamID); ackErr != nil {
				s.log.WarnContext(ctx, "reaper orphan PEL ack failed",
					slog.String("event", logger.EventRedisAckFailed),
					slog.String("queue", queue),
					slog.String("stream_id", entry.StreamID),
					slog.String("error", ackErr.Error()),
				)
			} else {
				s.log.InfoContext(ctx, "reaper acked orphan PEL entry",
					slog.String("event", logger.EventReaperAckOnly),
					slog.String("queue", queue),
					slog.String("stream_id", entry.StreamID),
					slog.String("reason", "stream_entry_missing"),
				)
			}
			continue
		}

		env, err := ports.DecodeStreamEnvelope(queue, msg.Values)
		if err != nil {
			if s.metrics != nil {
				s.metrics.IncPELUndecodable(queue)
			}
			delay := s.recordUndecodable(queue, entry.StreamID)
			s.log.WarnContext(ctx, "reaper encountered undecodable PEL envelope; leaving in PEL",
				slog.String("event", logger.EventRedisEnvelopeInvalid),
				slog.String("queue", queue),
				slog.String("stream_id", entry.StreamID),
				slog.Duration("backoff", delay),
			)
			continue
		}
		s.clearBackoff(queue, entry.StreamID)

		// Preflight read-only DB check (§29.2).
		insp, err := s.store.InspectForReaper(ctx, env.JobID, env.EnqueueSeq)
		if err != nil {
			s.log.WarnContext(ctx, "reaper DB inspection failed",
				slog.String("job_id", env.JobID),
				slog.String("queue", queue),
				slog.String("error", err.Error()),
			)
			continue
		}

		if isPreflightSafeToAck(insp, env.EnqueueSeq) {
			if ackErr := s.stream.Ack(ctx, queue, entry.StreamID); ackErr != nil {
				s.log.WarnContext(ctx, "reaper preflight ack failed",
					slog.String("event", logger.EventRedisAckFailed),
					slog.String("job_id", env.JobID),
					slog.String("queue", queue),
					slog.String("stream_id", entry.StreamID),
					slog.String("error", ackErr.Error()),
				)
			} else {
				s.log.InfoContext(ctx, "reaper acked stale or already-finalized message",
					slog.String("event", logger.EventReaperAckOnly),
					slog.String("job_id", env.JobID),
					slog.String("queue", queue),
					slog.String("stream_id", entry.StreamID),
					slog.Int64("enqueue_seq", env.EnqueueSeq),
				)
			}
			continue
		}

		if insp.Status == domain.JobStatusProcessing && insp.EnqueueSeq == env.EnqueueSeq && insp.LeaseActive {
			// Worker lease is still active in MySQL; do not claim or ACK (§29.2).
			continue
		}

		// Guarded XCLAIM with min-idle condition.
		_, claimed, err := s.stream.ClaimMessage(ctx, queue, s.config.ConsumerID, s.config.MinIdle, entry.StreamID)
		if err != nil {
			s.log.WarnContext(ctx, "reaper XCLAIM failed",
				slog.String("job_id", env.JobID),
				slog.String("queue", queue),
				slog.String("stream_id", entry.StreamID),
				slog.String("error", err.Error()),
			)
			continue
		}
		if !claimed {
			continue
		}

		// Log only after XCLAIM actually succeeded (§9.5).
		s.log.InfoContext(ctx, "reaper claimed idle PEL message",
			slog.String("event", logger.EventReaperMessageReclaimed),
			slog.String("job_id", env.JobID),
			slog.String("queue", queue),
			slog.String("stream_id", entry.StreamID),
			slog.Int64("enqueue_seq", env.EnqueueSeq),
		)

		res, err := s.store.RecoverClaimedMessage(ctx, env.JobID, env.EnqueueSeq, s.idGen.NewID)
		if err != nil {
			// Never XACK on DB commit failure (§8.4, §29.2).
			s.log.WarnContext(ctx, "reaper DB recovery transaction failed; skipping ACK",
				slog.String("event", logger.EventDBCommitFailed),
				slog.String("job_id", env.JobID),
				slog.String("queue", queue),
				slog.String("stream_id", entry.StreamID),
				slog.String("error", err.Error()),
			)
			continue
		}

		switch res.Outcome {
		case ports.ReaperOutcomePreserveWorker:
			// Active lease or state changed concurrently; preserve active worker, no requeue, no ACK (§29.2).
			continue

		case ports.ReaperOutcomeSafeToAck, ports.ReaperOutcomeNotFound:
			if ackErr := s.stream.Ack(ctx, queue, entry.StreamID); ackErr != nil {
				s.log.WarnContext(ctx, "reaper post-claim ack failed",
					slog.String("event", logger.EventRedisAckFailed),
					slog.String("job_id", env.JobID),
					slog.String("queue", queue),
					slog.String("stream_id", entry.StreamID),
					slog.String("error", ackErr.Error()),
				)
			} else {
				s.log.InfoContext(ctx, "reaper acked safe message after DB recheck",
					slog.String("event", logger.EventReaperAckOnly),
					slog.String("job_id", env.JobID),
					slog.String("queue", queue),
					slog.String("stream_id", entry.StreamID),
				)
			}

		case ports.ReaperOutcomeRecoveredRequeued:
			s.log.InfoContext(ctx, "reaper recovered job and emitted new generation",
				slog.String("event", logger.EventReaperJobRecovered),
				slog.String("job_id", res.JobID),
				slog.String("queue", res.Queue),
				slog.String("type", res.Type),
				slog.String("previous_status", string(res.PreviousStatus)),
				slog.Int64("old_enqueue_seq", env.EnqueueSeq),
				slog.Int64("new_enqueue_seq", res.NewEnqueueSeq),
			)
			if ackErr := s.stream.Ack(ctx, queue, entry.StreamID); ackErr != nil {
				s.log.WarnContext(ctx, "reaper ack failed after committed recovery",
					slog.String("event", logger.EventRedisAckFailed),
					slog.String("job_id", res.JobID),
					slog.String("queue", queue),
					slog.String("stream_id", entry.StreamID),
					slog.String("error", ackErr.Error()),
				)
			}

		case ports.ReaperOutcomeDead:
			s.log.WarnContext(ctx, "reaper marked expired job dead after max attempts",
				slog.String("event", logger.EventReaperJobDead),
				slog.String("job_id", res.JobID),
				slog.String("queue", res.Queue),
				slog.String("type", res.Type),
				slog.Int("attempts", res.Attempts),
				slog.Int("max_attempts", res.MaxAttempts),
			)
			if ackErr := s.stream.Ack(ctx, queue, entry.StreamID); ackErr != nil {
				s.log.WarnContext(ctx, "reaper ack failed after dead commit",
					slog.String("event", logger.EventRedisAckFailed),
					slog.String("job_id", res.JobID),
					slog.String("queue", queue),
					slog.String("stream_id", entry.StreamID),
					slog.String("error", ackErr.Error()),
				)
			}
		}
	}
	return nil
}

func isPreflightSafeToAck(insp ports.ReaperInspection, messageSeq int64) bool {
	if !insp.Found {
		return true
	}
	if insp.Status.IsTerminal() {
		return true
	}
	if insp.EnqueueSeq > messageSeq {
		return true
	}
	if insp.Status == domain.JobStatusRetrying && insp.EnqueueSeq == messageSeq && insp.HasSchedule {
		return true
	}
	return false
}

func (s *Service) cleanupIdleConsumers(ctx context.Context, queue string) {
	if s.config.ConsumerIdle <= 0 {
		return
	}
	consumers, err := s.stream.ListConsumers(ctx, queue)
	if err != nil {
		return
	}
	for _, c := range consumers {
		if c.Name == s.config.ConsumerID || c.Pending > 0 || c.Idle < s.config.ConsumerIdle {
			continue
		}
		if err := s.stream.DeleteConsumer(ctx, queue, c.Name); err == nil {
			s.log.InfoContext(ctx, "reaper deleted idle zero-pending consumer",
				slog.String("event", logger.EventReaperConsumerDeleted),
				slog.String("queue", queue),
				slog.String("consumer", c.Name),
				slog.Duration("idle", c.Idle),
			)
		}
	}
}

func (s *Service) isBackedOff(queue, streamID string) bool {
	key := queue + "|" + streamID
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.undecodable[key]
	if !ok {
		return false
	}
	return s.nowFunc().Before(st.until)
}

func (s *Service) recordUndecodable(queue, streamID string) time.Duration {
	key := queue + "|" + streamID
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.undecodable[key]
	st.attempts++
	delay := domain.PublishBackoff(st.attempts)
	st.until = s.nowFunc().Add(delay)
	s.undecodable[key] = st
	return delay
}

func (s *Service) clearBackoff(queue, streamID string) {
	key := queue + "|" + streamID
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.undecodable, key)
}
