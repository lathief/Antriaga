package jobs

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/lathief/Antriaga/internal/application/ports"
	"github.com/lathief/Antriaga/internal/domain"
	"github.com/lathief/Antriaga/internal/platform/logger"
)

// CreateConfig configures admission thresholds and defaults for CreateJob.
type CreateConfig struct {
	DefaultPayloadVersion   uint16
	DefaultMaxAttempts      int
	MaxOutstandingPerClient int
	OutstandingHighWater    int
	OutboxHighWater         int
}

// CreateService implements atomic job creation, deduplication, admission control, and transactional outbox (§9.1, §27.7, §28.2).
type CreateService struct {
	uow      ports.CreateJobUnitOfWork
	jobs     ports.JobRepository
	outbox   ports.OutboxRepository
	ids      ports.IDGenerator
	registry *domain.Registry
	log      *slog.Logger
	cfg      CreateConfig

	// Optional clock hook for deterministic fixture tests (nil in production -> uses MySQL UTC_TIMESTAMP(3)).
	nowOverride func(ctx context.Context) (time.Time, error)
}

// NewCreateService creates a CreateService.
func NewCreateService(
	uow ports.CreateJobUnitOfWork,
	jobRepo ports.JobRepository,
	outboxRepo ports.OutboxRepository,
	ids ports.IDGenerator,
	registry *domain.Registry,
	log *slog.Logger,
	cfg CreateConfig,
) *CreateService {
	if cfg.DefaultPayloadVersion == 0 {
		cfg.DefaultPayloadVersion = domain.DefaultPayloadVer
	}
	if cfg.DefaultMaxAttempts <= 0 {
		cfg.DefaultMaxAttempts = domain.DefaultMaxAttempts
	}
	if cfg.MaxOutstandingPerClient <= 0 {
		cfg.MaxOutstandingPerClient = 1000
	}
	if cfg.OutstandingHighWater <= 0 {
		cfg.OutstandingHighWater = 20000
	}
	if cfg.OutboxHighWater <= 0 {
		cfg.OutboxHighWater = 10000
	}
	if log == nil {
		log = slog.Default()
	}
	return &CreateService{
		uow:      uow,
		jobs:     jobRepo,
		outbox:   outboxRepo,
		ids:      ids,
		registry: registry,
		log:      log,
		cfg:      cfg,
	}
}

// WithNowOverride injects a deterministic clock for tests; production always uses MySQL UTC_TIMESTAMP(3).
func (s *CreateService) WithNowOverride(fn func(ctx context.Context) (time.Time, error)) {
	s.nowOverride = fn
}

// CreateJobCommand carries validated inputs from the HTTP adapter to CreateService.
type CreateJobCommand struct {
	Principal      domain.AuthPrincipal
	RawBody        []byte
	IdempotencyKey string
	HasIdempKey    bool
	RequestID      string
}

// CreateJobResult returns the persisted (or replayed) job.
type CreateJobResult struct {
	Job      domain.Job
	Replayed bool
}

// Execute validates, deduplicates, enforces admission quotas, and atomically persists job + immediate outbox.
func (s *CreateService) Execute(ctx context.Context, cmd CreateJobCommand) (CreateJobResult, error) {
	if cmd.HasIdempKey {
		if err := domain.ValidateIdempotencyKey(cmd.IdempotencyKey); err != nil {
			return CreateJobResult{}, err
		}
	}

	canon, err := domain.CanonicalizeCreateJobRequest(cmd.RawBody, s.registry, s.cfg.DefaultPayloadVersion, s.cfg.DefaultMaxAttempts)
	if err != nil {
		return CreateJobResult{}, err
	}

	// Fast-path replay lookup before checking global watermarks so committed replays succeed even under backpressure (§28.2).
	if cmd.HasIdempKey {
		existing, err := s.jobs.FindByIdempotencyKey(ctx, cmd.Principal.ClientID, cmd.IdempotencyKey)
		if err == nil {
			return s.resolveExisting(cmd, *existing, canon.RequestHash)
		}
		if !errors.Is(err, domain.ErrJobNotFound) {
			return CreateJobResult{}, err
		}
	}

	// Global backpressure check BEFORE taking the clients row lock to keep lock hold time minimal (§28.2).
	activeGlobal, err := s.jobs.CountActiveGlobalBounded(ctx, s.cfg.OutstandingHighWater)
	if err != nil {
		return CreateJobResult{}, err
	}
	if activeGlobal >= s.cfg.OutstandingHighWater {
		return CreateJobResult{}, domain.ErrSystemBackpressure
	}
	pendingOutbox, err := s.outbox.CountPendingGlobalBounded(ctx, s.cfg.OutboxHighWater)
	if err != nil {
		return CreateJobResult{}, err
	}
	if pendingOutbox >= s.cfg.OutboxHighWater {
		return CreateJobResult{}, domain.ErrSystemBackpressure
	}

	jobID, err := s.ids.NewID()
	if err != nil {
		return CreateJobResult{}, err
	}
	var outboxID string
	if canon.ScheduledAt == nil {
		outboxID, err = s.ids.NewID()
		if err != nil {
			return CreateJobResult{}, err
		}
	}

	var (
		createdJob domain.Job
		replayed   bool
		raceDup    bool
	)

	txErr := s.uow.WithinTx(ctx, func(txCtx context.Context, tx ports.CreateJobTxRepos) error {
		// Lock client row first (lock order: client -> job, §28.2).
		client, err := tx.Clients.FindByIDForUpdate(txCtx, cmd.Principal.ClientID)
		if err != nil {
			return err
		}
		if !client.IsActive() {
			return domain.ErrClientDisabled
		}
		if !client.AllowsJobType(canon.Type) {
			return domain.ErrJobTypeNotAllowed
		}

		// Check dedup inside lock before consuming a quota slot or rejecting past scheduled_at (§27.7, §28.2).
		if cmd.HasIdempKey {
			existing, err := tx.Jobs.FindByIdempotencyKey(txCtx, cmd.Principal.ClientID, cmd.IdempotencyKey)
			if err == nil {
				if existing.RequestHash == nil || *existing.RequestHash != canon.RequestHash {
					return domain.ErrIdempotencyConflict
				}
				createdJob = *existing
				replayed = true
				return nil
			}
			if !errors.Is(err, domain.ErrJobNotFound) {
				return err
			}
		}

		var dbNow time.Time
		if s.nowOverride != nil {
			dbNow, err = s.nowOverride(txCtx)
		} else {
			dbNow, err = tx.DBNow(txCtx)
		}
		if err != nil {
			return err
		}
		dbNow = dbNow.UTC().Truncate(time.Millisecond)

		// For new inserts, scheduled_at must be strictly greater than MySQL UTC time (§12.4, §27.7).
		if canon.ScheduledAt != nil && !canon.ScheduledAt.After(dbNow) {
			return &domain.ValidationError{
				Sentinel: domain.ErrInvalidSchedule,
				Message:  "scheduled_at must be in the future",
				Details:  []domain.ValidationDetail{{Field: "scheduled_at", Reason: "must be strictly greater than current UTC time"}},
			}
		}

		// Per-client durable active-job quota (includes scheduled, queued, retrying, processing).
		clientActive, err := tx.Jobs.CountActiveByClient(txCtx, cmd.Principal.ClientID, s.cfg.MaxOutstandingPerClient)
		if err != nil {
			return err
		}
		if clientActive >= s.cfg.MaxOutstandingPerClient {
			return domain.ErrClientQueueLimitExceeded
		}

		status := domain.JobStatusQueued
		if canon.ScheduledAt != nil {
			status = domain.JobStatusScheduled
		}

		var idempPtr, hashPtr *string
		if cmd.HasIdempKey {
			k := cmd.IdempotencyKey
			h := canon.RequestHash
			idempPtr = &k
			hashPtr = &h
		}

		job := domain.Job{
			ID:             jobID,
			ClientID:       cmd.Principal.ClientID,
			Queue:          canon.Queue,
			Type:           canon.Type,
			Payload:        canon.PayloadRaw,
			PayloadVersion: canon.PayloadVersion,
			Status:         status,
			Attempts:       0,
			MaxAttempts:    canon.MaxAttempts,
			EnqueueSeq:     1,
			ScheduledAt:    canon.ScheduledAt,
			IdempotencyKey: idempPtr,
			RequestHash:    hashPtr,
			CreatedAt:      dbNow,
			UpdatedAt:      dbNow,
		}

		if err := tx.Jobs.Insert(txCtx, job); err != nil {
			if cmd.HasIdempKey && errors.Is(err, domain.ErrIdempotencyConflict) {
				raceDup = true
			}
			return err
		}

		// Immediate jobs insert pending outbox with available_at = dbNow in the same TX (§9.1).
		// Scheduled jobs do NOT insert an outbox until due (§9.3).
		if status == domain.JobStatusQueued {
			ev := domain.OutboxEvent{
				ID:          outboxID,
				JobID:       job.ID,
				EnqueueSeq:  1,
				EventType:   "job.ready",
				Status:      domain.OutboxStatusPending,
				AvailableAt: dbNow,
				CreatedAt:   dbNow,
				UpdatedAt:   dbNow,
			}
			if err := tx.Outbox.Insert(txCtx, ev); err != nil {
				return err
			}
		}

		createdJob = job
		return nil
	})

	if txErr != nil {
		// Concurrent unique-key collision: rollback already happened; read committed winner in a fresh read (§27.7).
		if raceDup && cmd.HasIdempKey {
			winner, findErr := s.jobs.FindByIdempotencyKey(ctx, cmd.Principal.ClientID, cmd.IdempotencyKey)
			if findErr == nil {
				return s.resolveExisting(cmd, *winner, canon.RequestHash)
			}
		}
		if isInfrastructureErr(txErr) {
			s.log.Error("create job transaction failed",
				slog.String("event", logger.EventDBCommitFailed),
				slog.String("request_id", cmd.RequestID),
				slog.String("client_id", cmd.Principal.ClientID),
			)
		}
		return CreateJobResult{}, txErr
	}

	// Emit lifecycle log ONLY AFTER MySQL commit succeeded (§16.1).
	if replayed {
		s.log.Info("job submission replayed",
			slog.String("event", logger.EventJobReplayed),
			slog.String("request_id", cmd.RequestID),
			slog.String("client_id", cmd.Principal.ClientID),
			slog.String("api_key_id", cmd.Principal.APIKeyID),
			slog.String("job_id", createdJob.ID),
			slog.String("queue", createdJob.Queue),
			slog.String("job_type", createdJob.Type),
			slog.String("status", string(createdJob.Status)),
		)
	} else {
		s.log.Info("job accepted",
			slog.String("event", logger.EventJobAccepted),
			slog.String("request_id", cmd.RequestID),
			slog.String("client_id", cmd.Principal.ClientID),
			slog.String("api_key_id", cmd.Principal.APIKeyID),
			slog.String("job_id", createdJob.ID),
			slog.String("queue", createdJob.Queue),
			slog.String("job_type", createdJob.Type),
			slog.String("status", string(createdJob.Status)),
		)
	}

	return CreateJobResult{Job: createdJob, Replayed: replayed}, nil
}

func (s *CreateService) resolveExisting(cmd CreateJobCommand, existing domain.Job, reqHash string) (CreateJobResult, error) {
	if existing.RequestHash == nil || *existing.RequestHash != reqHash {
		return CreateJobResult{}, domain.ErrIdempotencyConflict
	}
	s.log.Info("job submission replayed",
		slog.String("event", logger.EventJobReplayed),
		slog.String("request_id", cmd.RequestID),
		slog.String("client_id", cmd.Principal.ClientID),
		slog.String("api_key_id", cmd.Principal.APIKeyID),
		slog.String("job_id", existing.ID),
		slog.String("queue", existing.Queue),
		slog.String("job_type", existing.Type),
		slog.String("status", string(existing.Status)),
	)
	return CreateJobResult{Job: existing, Replayed: true}, nil
}

func isInfrastructureErr(err error) bool {
	return !errors.Is(err, domain.ErrClientDisabled) &&
		!errors.Is(err, domain.ErrClientNotFound) &&
		!errors.Is(err, domain.ErrJobTypeNotAllowed) &&
		!errors.Is(err, domain.ErrIdempotencyConflict) &&
		!errors.Is(err, domain.ErrInvalidSchedule) &&
		!errors.Is(err, domain.ErrClientQueueLimitExceeded) &&
		!errors.Is(err, domain.ErrSystemBackpressure) &&
		!errors.Is(err, domain.ErrValidationFailed)
}
