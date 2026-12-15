package worker

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lathief/Antriaga/internal/application/ports"
	"github.com/lathief/Antriaga/internal/domain"
	"github.com/lathief/Antriaga/internal/platform/logger"
)

// Config controls bounded worker concurrency, lease heartbeat, and shutdown grace (§9.2, §28.1).
type Config struct {
	WorkerID          string
	Queues            []string
	Concurrency       int
	ConsumeBatchMax   int
	ReadBlockDuration time.Duration
	ExecutionTimeout  time.Duration
	LeaseTTL          time.Duration
	HeartbeatInterval time.Duration
	ShutdownGrace     time.Duration
	RetryPolicy       domain.RetryPolicy
}

// MetricsObserver is a narrow low-cardinality metrics sink for worker events (§16.10).
type MetricsObserver interface {
	IncCompleted(jobType, queue string)
	IncDead(jobType, queue, reason string)
	IncRetried(jobType, queue string)
	AddInflight(queue string, delta float64)
	SetAvailableSlots(n float64)
	IncLeaseLost(queue string)
	IncPELUndecodable(queue string)
	IncAckError(queue string)
	IncDBCommitError(component string)
}

// Service consumes Redis Streams within bounded concurrency slots, manages DB leases/heartbeats,
// executes handlers, and ACKs only after durable DB commits (§8.4, §9.2, §28.1).
type Service struct {
	consumer ports.StreamConsumer
	store    ports.JobExecutionStore
	handlers *HandlerRegistry
	ids      ports.IDGenerator
	log      *slog.Logger
	metrics  MetricsObserver
	cfg      Config

	sem       chan struct{}
	slotFreed chan struct{}
	inflight  atomic.Int64
	wg        sync.WaitGroup
}

// NewService constructs a bounded worker Service.
func NewService(
	consumer ports.StreamConsumer,
	store ports.JobExecutionStore,
	handlers *HandlerRegistry,
	ids ports.IDGenerator,
	log *slog.Logger,
	metrics MetricsObserver,
	cfg Config,
) *Service {
	if cfg.Concurrency <= 0 {
		cfg.Concurrency = 10
	}
	if cfg.ConsumeBatchMax <= 0 {
		cfg.ConsumeBatchMax = cfg.Concurrency
	}
	if cfg.ReadBlockDuration <= 0 {
		cfg.ReadBlockDuration = 2 * time.Second
	}
	if cfg.ExecutionTimeout <= 0 {
		cfg.ExecutionTimeout = 5 * time.Minute
	}
	if cfg.LeaseTTL <= 0 {
		cfg.LeaseTTL = 90 * time.Second
	}
	if cfg.HeartbeatInterval <= 0 || cfg.HeartbeatInterval >= cfg.LeaseTTL {
		cfg.HeartbeatInterval = cfg.LeaseTTL / 3
	}
	if cfg.ShutdownGrace <= 0 {
		cfg.ShutdownGrace = 30 * time.Second
	}
	if log == nil {
		log = slog.Default()
	}

	s := &Service{
		consumer:  consumer,
		store:     store,
		handlers:  handlers,
		ids:       ids,
		log:       log,
		metrics:   metrics,
		cfg:       cfg,
		sem:       make(chan struct{}, cfg.Concurrency),
		slotFreed: make(chan struct{}, 1),
	}
	if metrics != nil {
		metrics.SetAvailableSlots(float64(cfg.Concurrency))
	}
	return s
}

// Run consumes and processes jobs until ctx is cancelled, then drains up to ShutdownGrace (§28.1, §16.8).
func (s *Service) Run(ctx context.Context) error {
	if err := s.consumer.EnsureGroups(ctx, s.cfg.Queues); err != nil {
		s.log.WarnContext(ctx, "Initial Redis group setup failed; runtime NOGROUP recovery remains active",
			slog.String("error_code", "REDIS_GROUP_INIT_FAILED"),
		)
	}

	// Execution context stays alive during ShutdownGrace so in-flight jobs can finish and commit.
	execCtx, cancelExec := context.WithCancel(context.Background())
	defer cancelExec()

	s.log.Info("worker starting",
		slog.String("event", logger.EventComponentStarted),
		slog.String("worker_id", s.cfg.WorkerID),
		slog.Int("concurrency", s.cfg.Concurrency),
	)

	var backoff time.Duration
	for ctx.Err() == nil {
		available := cap(s.sem) - len(s.sem)
		if available <= 0 {
			// §28.1: never call XREADGROUP without available concurrency slots.
			select {
			case <-ctx.Done():
				continue
			case <-s.slotFreed:
				continue
			}
		}

		batch := available
		if batch > s.cfg.ConsumeBatchMax {
			batch = s.cfg.ConsumeBatchMax
		}

		msgs, err := s.consumer.ReadGroup(ctx, s.cfg.WorkerID, s.cfg.Queues, int64(batch), s.cfg.ReadBlockDuration)
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			if backoff == 0 {
				backoff = 200 * time.Millisecond
			} else if backoff < 5*time.Second {
				backoff *= 2
			}
			s.log.WarnContext(ctx, "Redis ReadGroup failed; backing off",
				slog.String("error_code", "REDIS_READGROUP_FAILED"),
				slog.Int64("backoff_ms", backoff.Milliseconds()),
			)
			select {
			case <-ctx.Done():
			case <-time.After(backoff):
			}
			continue
		}
		backoff = 0

		for _, msg := range msgs {
			// Acquire slot strictly before launching goroutine (§28.1).
			select {
			case s.sem <- struct{}{}:
			case <-ctx.Done():
				break
			}
			if s.metrics != nil {
				s.metrics.SetAvailableSlots(float64(cap(s.sem) - len(s.sem)))
			}
			s.inflight.Add(1)
			s.wg.Add(1)
			go func(m ports.StreamMessage) {
				defer func() {
					<-s.sem
					s.inflight.Add(-1)
					if s.metrics != nil {
						s.metrics.SetAvailableSlots(float64(cap(s.sem) - len(s.sem)))
					}
					select {
					case s.slotFreed <- struct{}{}:
					default:
					}
					s.wg.Done()
				}()
				s.ProcessMessage(execCtx, m)
			}(msg)
		}
	}

	// Graceful shutdown: stop consuming new messages and drain in-flight jobs within ShutdownGrace (§16.8 #10).
	startStop := time.Now()
	inFlightAtStop := s.inflight.Load()
	s.log.Info("worker stopping",
		slog.String("event", logger.EventComponentStopping),
		slog.String("worker_id", s.cfg.WorkerID),
		slog.Int64("inflight_jobs", inFlightAtStop),
	)

	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()

	drained := false
	select {
	case <-done:
		drained = true
	case <-time.After(s.cfg.ShutdownGrace):
		cancelExec()
		// Wait briefly for cancelled handlers to unwind cleanly.
		select {
		case <-done:
			drained = s.inflight.Load() == 0
		case <-time.After(2 * time.Second):
		}
	}

	s.log.Info("worker stopped",
		slog.String("event", logger.EventComponentStopped),
		slog.String("worker_id", s.cfg.WorkerID),
		slog.Int64("inflight_jobs", s.inflight.Load()),
		slog.Bool("drained", drained),
		slog.Int64("shutdown_duration_ms", time.Since(startStop).Milliseconds()),
	)
	return nil
}

// ProcessMessage executes the full lifecycle for one Redis Stream delivery (§8.2, §8.4, §9.2).
// Exported so unit and integration tests can exercise deterministic single-message flows cleanly.
func (s *Service) ProcessMessage(ctx context.Context, msg ports.StreamMessage) {
	s.log.DebugContext(ctx, "Redis message received",
		slog.String("event", logger.EventRedisMessageReceived),
		slog.String("queue", msg.Queue),
		slog.String("stream_id", msg.StreamID),
	)

	env, err := ports.DecodeStreamEnvelope(msg.Queue, msg.Values)
	if err != nil {
		// §8.2: never claim, mutate DB, or ACK undecodable envelopes; leave in PEL and increment metric.
		if s.metrics != nil {
			s.metrics.IncPELUndecodable(msg.Queue)
		}
		errCode := "INVALID_STREAM_ENVELOPE"
		if errors.Is(err, ports.ErrUnsupportedEnvelopeSchema) {
			errCode = "UNSUPPORTED_STREAM_SCHEMA_VERSION"
		}
		s.log.ErrorContext(ctx, "Undecodable Redis stream envelope left in PEL",
			slog.String("event", logger.EventRedisEnvelopeInvalid),
			slog.String("queue", msg.Queue),
			slog.String("stream_id", msg.StreamID),
			slog.String("error_code", errCode),
		)
		return
	}

	leaseToken, err := s.ids.NewID()
	if err != nil {
		s.log.ErrorContext(ctx, "Failed to generate lease token",
			slog.String("event", logger.EventDBCommitFailed),
			slog.String("job_id", env.JobID),
			slog.String("error_code", "LEASE_TOKEN_GEN_FAILED"),
		)
		return
	}

	claim, err := s.store.ClaimJob(ctx, env.JobID, env.Queue, env.EnqueueSeq, s.cfg.WorkerID, leaseToken, s.cfg.LeaseTTL)
	if err != nil {
		if s.metrics != nil {
			s.metrics.IncDBCommitError("worker")
		}
		s.log.ErrorContext(ctx, "Job claim transaction failed",
			slog.String("event", logger.EventDBCommitFailed),
			slog.String("job_id", env.JobID),
			slog.String("event_id", env.EventID),
			slog.String("queue", env.Queue),
			slog.Int64("enqueue_seq", env.EnqueueSeq),
			slog.String("stream_id", msg.StreamID),
			slog.String("error_code", "JOB_CLAIM_FAILED"),
		)
		return
	}

	switch claim.Outcome {
	case ports.ClaimOutcomeSafeAck:
		s.ackMessage(ctx, env.Queue, msg.StreamID, env.JobID, env.EventID)
		return
	case ports.ClaimOutcomeKeepPending:
		return
	case ports.ClaimOutcomeClaimed:
	default:
		return
	}

	if s.metrics != nil {
		s.metrics.AddInflight(claim.Job.Queue, 1)
		defer s.metrics.AddInflight(claim.Job.Queue, -1)
	}

	s.log.InfoContext(ctx, "Job claimed by worker",
		slog.String("event", logger.EventJobClaimed),
		slog.String("job_id", claim.Job.ID),
		slog.String("event_id", env.EventID),
		slog.String("queue", claim.Job.Queue),
		slog.String("job_type", claim.Job.Type),
		slog.String("worker_id", s.cfg.WorkerID),
		slog.Int("attempt_number", claim.AttemptNumber),
		slog.Int("max_attempts", claim.Job.MaxAttempts),
		slog.Int64("enqueue_seq", env.EnqueueSeq),
		slog.String("stream_id", msg.StreamID),
	)

	// Start execution timeout and heartbeat AFTER DB claim commits (§28.1).
	execCtx, cancelExec := context.WithTimeout(ctx, s.cfg.ExecutionTimeout)
	defer cancelExec()

	var leaseLostByHeartbeat atomic.Bool
	hbStop := make(chan struct{})
	var hbWG sync.WaitGroup
	hbWG.Add(1)
	go func() {
		defer hbWG.Done()
		s.runHeartbeat(execCtx, hbStop, cancelExec, &leaseLostByHeartbeat, claim.Job.ID, claim.Job.Queue, claim.LeaseToken, claim.AttemptNumber)
	}()

	s.log.DebugContext(execCtx, "Job handler started",
		slog.String("event", logger.EventJobStarted),
		slog.String("job_id", claim.Job.ID),
		slog.String("job_type", claim.Job.Type),
		slog.Int("attempt_number", claim.AttemptNumber),
	)

	resultJSON, execErr := s.executeHandler(execCtx, claim)

	// Stop heartbeat loop cleanly before finalizing so no intra-worker heartbeat/finish race occurs.
	close(hbStop)
	hbWG.Wait()

	if leaseLostByHeartbeat.Load() {
		// §9.2: heartbeat already observed ErrLostLease and logged worker.lease_lost; abandon local result without ACK.
		return
	}

	// Finalization uses a bounded background context so a cancelled shutdown ctx doesn't abort committing finished work,
	// while still bounded by DB timeout.
	finCtx, cancelFin := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelFin()

	if execErr == nil {
		fin, err := s.store.FinishCompleted(finCtx, claim.Job.ID, claim.AttemptNumber, claim.LeaseToken, resultJSON, claim.StartedAt)
		if errors.Is(err, domain.ErrLostLease) {
			s.recordLeaseLost(finCtx, claim.Job.ID, claim.Job.Queue, claim.AttemptNumber)
			return
		}
		if err != nil {
			if s.metrics != nil {
				s.metrics.IncDBCommitError("worker")
			}
			s.log.ErrorContext(finCtx, "Job completion DB commit failed",
				slog.String("event", logger.EventDBCommitFailed),
				slog.String("job_id", claim.Job.ID),
				slog.Int("attempt_number", claim.AttemptNumber),
				slog.String("error_code", "JOB_FINALIZE_COMMIT_FAILED"),
			)
			return
		}
		if s.metrics != nil {
			s.metrics.IncCompleted(claim.Job.Type, claim.Job.Queue)
		}
		s.log.InfoContext(finCtx, "Job completed after MySQL commit",
			slog.String("event", logger.EventJobCompleted),
			slog.String("job_id", claim.Job.ID),
			slog.String("queue", claim.Job.Queue),
			slog.String("job_type", claim.Job.Type),
			slog.Int("attempt_number", claim.AttemptNumber),
			slog.Int64("duration_ms", fin.DurationMS),
			slog.String("from_status", string(domain.JobStatusProcessing)),
			slog.String("to_status", string(domain.JobStatusCompleted)),
		)
		s.ackMessage(finCtx, env.Queue, msg.StreamID, claim.Job.ID, env.EventID)
		return
	}

	classified := classifyExecutionError(execErr)
	errorKind := "permanent"
	if classified.Retryable {
		errorKind = "retryable"
	}

	if classified.Retryable && claim.AttemptNumber < claim.Job.MaxAttempts {
		delay := s.cfg.RetryPolicy.NextDelay(claim.AttemptNumber, classified.RetryAfter)
		fin, err := s.store.FinishRetry(
			finCtx,
			claim.Job.ID,
			claim.AttemptNumber,
			claim.LeaseToken,
			classified.Code,
			classified.SafeReason,
			delay,
			claim.StartedAt,
		)
		if errors.Is(err, domain.ErrLostLease) {
			s.recordLeaseLost(finCtx, claim.Job.ID, claim.Job.Queue, claim.AttemptNumber)
			return
		}
		if err != nil {
			if s.metrics != nil {
				s.metrics.IncDBCommitError("worker")
			}
			s.log.ErrorContext(finCtx, "Job retry DB commit failed",
				slog.String("event", logger.EventDBCommitFailed),
				slog.String("job_id", claim.Job.ID),
				slog.Int("attempt_number", claim.AttemptNumber),
				slog.String("error_code", "JOB_RETRY_COMMIT_FAILED"),
			)
			return
		}

		if s.metrics != nil {
			s.metrics.IncRetried(claim.Job.Type, claim.Job.Queue)
		}
		s.log.WarnContext(finCtx, "Job handler returned retryable error",
			slog.String("event", logger.EventJobAttemptFailed),
			slog.String("job_id", claim.Job.ID),
			slog.String("queue", claim.Job.Queue),
			slog.String("job_type", claim.Job.Type),
			slog.Int("attempt_number", claim.AttemptNumber),
			slog.Int("max_attempts", claim.Job.MaxAttempts),
			slog.String("error_code", classified.Code),
			slog.String("error_kind", errorKind),
		)
		nextRunStr := ""
		if fin.NextRunAt != nil {
			nextRunStr = fin.NextRunAt.UTC().Format(time.RFC3339Nano)
		}
		s.log.WarnContext(finCtx, "Retry scheduled after MySQL commit",
			slog.String("event", logger.EventJobRetryScheduled),
			slog.String("job_id", claim.Job.ID),
			slog.String("queue", claim.Job.Queue),
			slog.String("job_type", claim.Job.Type),
			slog.Int("attempt_number", claim.AttemptNumber),
			slog.String("error_code", classified.Code),
			slog.String("error_kind", errorKind),
			slog.Int64("retry_delay_ms", delay.Milliseconds()),
			slog.String("next_run_at", nextRunStr),
			slog.String("from_status", string(domain.JobStatusProcessing)),
			slog.String("to_status", string(domain.JobStatusRetrying)),
		)
		s.ackMessage(finCtx, env.Queue, msg.StreamID, claim.Job.ID, env.EventID)
		return
	}

	// Permanent error or max_attempts exhausted -> commit dead (§8.4, §9.2, §9.4).
	deadReason := "permanent_error"
	if classified.Retryable && claim.AttemptNumber >= claim.Job.MaxAttempts {
		deadReason = "max_attempts_exhausted"
	}

	_, err = s.store.FinishDead(
		finCtx,
		claim.Job.ID,
		claim.AttemptNumber,
		claim.LeaseToken,
		classified.Code,
		classified.SafeReason,
		claim.StartedAt,
	)
	if errors.Is(err, domain.ErrLostLease) {
		s.recordLeaseLost(finCtx, claim.Job.ID, claim.Job.Queue, claim.AttemptNumber)
		return
	}
	if err != nil {
		if s.metrics != nil {
			s.metrics.IncDBCommitError("worker")
		}
		s.log.ErrorContext(finCtx, "Job dead DB commit failed",
			slog.String("event", logger.EventDBCommitFailed),
			slog.String("job_id", claim.Job.ID),
			slog.Int("attempt_number", claim.AttemptNumber),
			slog.String("error_code", "JOB_DEAD_COMMIT_FAILED"),
		)
		return
	}

	if s.metrics != nil {
		s.metrics.IncDead(claim.Job.Type, claim.Job.Queue, deadReason)
	}
	s.log.WarnContext(finCtx, "Job attempt failed terminally",
		slog.String("event", logger.EventJobAttemptFailed),
		slog.String("job_id", claim.Job.ID),
		slog.String("queue", claim.Job.Queue),
		slog.String("job_type", claim.Job.Type),
		slog.Int("attempt_number", claim.AttemptNumber),
		slog.Int("max_attempts", claim.Job.MaxAttempts),
		slog.String("error_code", classified.Code),
		slog.String("error_kind", errorKind),
	)
	s.log.ErrorContext(finCtx, "Job moved to dead state",
		slog.String("event", logger.EventJobDead),
		slog.String("job_id", claim.Job.ID),
		slog.String("queue", claim.Job.Queue),
		slog.String("job_type", claim.Job.Type),
		slog.Int("attempt_number", claim.AttemptNumber),
		slog.Int("max_attempts", claim.Job.MaxAttempts),
		slog.String("error_code", classified.Code),
		slog.String("error_kind", errorKind),
		slog.String("reason", deadReason),
		slog.String("from_status", string(domain.JobStatusProcessing)),
		slog.String("to_status", string(domain.JobStatusDead)),
	)
	s.ackMessage(finCtx, env.Queue, msg.StreamID, claim.Job.ID, env.EventID)
}

func (s *Service) runHeartbeat(
	execCtx context.Context,
	stop <-chan struct{},
	cancelExec context.CancelFunc,
	lostFlag *atomic.Bool,
	jobID, queue, leaseToken string,
	attemptNumber int,
) {
	ticker := time.NewTicker(s.cfg.HeartbeatInterval)
	defer ticker.Stop()

	for {
		select {
		case <-stop:
			return
		case <-execCtx.Done():
			return
		case <-ticker.C:
			hbCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_, err := s.store.Heartbeat(hbCtx, jobID, leaseToken, s.cfg.LeaseTTL)
			cancel()
			if errors.Is(err, domain.ErrLostLease) {
				lostFlag.Store(true)
				s.recordLeaseLost(context.Background(), jobID, queue, attemptNumber)
				cancelExec()
				return
			}
			if err != nil {
				s.log.Warn("Worker heartbeat DB error",
					slog.String("job_id", jobID),
					slog.String("queue", queue),
					slog.Int("attempt_number", attemptNumber),
					slog.String("error_code", "HEARTBEAT_DB_ERROR"),
				)
			}
		}
	}
}

func (s *Service) executeHandler(ctx context.Context, claim ports.ClaimResult) (res []byte, err error) {
	handler, lookupErr := s.handlers.Lookup(claim.Job.Type, claim.Job.PayloadVersion)
	if lookupErr != nil {
		return nil, lookupErr
	}

	defer func() {
		if r := recover(); r != nil {
			s.log.ErrorContext(ctx, "Job handler panicked",
				slog.String("event", logger.EventWorkerHandlerPanic),
				slog.String("job_id", claim.Job.ID),
				slog.String("queue", claim.Job.Queue),
				slog.String("job_type", claim.Job.Type),
				slog.Int("attempt_number", claim.AttemptNumber),
				slog.String("error_code", "HANDLER_PANIC"),
			)
			res = nil
			err = &domain.ExecutionError{
				Code:       "HANDLER_PANIC",
				Retryable:  true,
				SafeReason: "job handler panicked during execution",
			}
		}
	}()

	return handler.Execute(ctx, ports.JobExecution{
		ClientID:       claim.Job.ClientID,
		JobID:          claim.Job.ID,
		AttemptNumber:  claim.AttemptNumber,
		Payload:        []byte(claim.Job.Payload),
		PayloadVersion: claim.Job.PayloadVersion,
		IdempotencyKey: claim.Job.Type + ":" + claim.Job.ClientID + ":" + claim.Job.ID,
	})
}

func (s *Service) recordLeaseLost(ctx context.Context, jobID, queue string, attemptNumber int) {
	if s.metrics != nil {
		s.metrics.IncLeaseLost(queue)
	}
	s.log.WarnContext(ctx, "Worker lease lost; abandoning result without ACK",
		slog.String("event", logger.EventWorkerLeaseLost),
		slog.String("job_id", jobID),
		slog.String("queue", queue),
		slog.Int("attempt_number", attemptNumber),
	)
}

func (s *Service) ackMessage(ctx context.Context, queue, streamID, jobID, eventID string) {
	if err := s.consumer.Ack(ctx, queue, streamID); err != nil {
		if s.metrics != nil {
			s.metrics.IncAckError(queue)
		}
		s.log.WarnContext(ctx, "Redis XACK failed after durable DB state",
			slog.String("event", logger.EventRedisAckFailed),
			slog.String("job_id", jobID),
			slog.String("event_id", eventID),
			slog.String("queue", queue),
			slog.String("stream_id", streamID),
			slog.String("error_code", "REDIS_ACK_FAILED"),
		)
		return
	}
	s.log.DebugContext(ctx, "Redis XACK succeeded",
		slog.String("event", logger.EventRedisAckSucceeded),
		slog.String("job_id", jobID),
		slog.String("event_id", eventID),
		slog.String("queue", queue),
		slog.String("stream_id", streamID),
	)
}

func classifyExecutionError(err error) *domain.ExecutionError {
	var execErr *domain.ExecutionError
	if errors.As(err, &execErr) {
		if execErr.Code == "" {
			execErr.Code = "HANDLER_ERROR"
		}
		if execErr.SafeReason == "" {
			execErr.SafeReason = execErr.Code
		}
		return execErr
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &domain.ExecutionError{
			Code:       "EXECUTION_TIMEOUT",
			Retryable:  true,
			SafeReason: "job execution exceeded timeout",
			Cause:      err,
		}
	}
	return &domain.ExecutionError{
		Code:       "UPSTREAM_ERROR",
		Retryable:  true,
		SafeReason: "transient handler execution error",
		Cause:      err,
	}
}
