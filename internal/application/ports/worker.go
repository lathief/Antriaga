package ports

import (
	"context"
	"time"

	"github.com/lathief/Antriaga/internal/domain"
)

// JobExecution carries trusted MySQL-backed execution metadata to a JobHandler (§10.1).
type JobExecution struct {
	ClientID       string
	JobID          string
	AttemptNumber  int
	Payload        []byte
	PayloadVersion uint16
	IdempotencyKey string
}

// JobHandler executes a single registered (job_type, payload_version) job (§10.1).
type JobHandler interface {
	Execute(ctx context.Context, execution JobExecution) (resultJSON []byte, err error)
}

// ClaimOutcome classifies the result of a worker conditional DB claim (§8.4, §9.2).
type ClaimOutcome int

const (
	// ClaimOutcomeClaimed means the worker owns the active lease and must execute the handler.
	ClaimOutcomeClaimed ClaimOutcome = iota
	// ClaimOutcomeSafeAck means MySQL proved the message is terminal, stale, or already scheduled for retry (§8.4).
	ClaimOutcomeSafeAck
	// ClaimOutcomeKeepPending means the message must remain in the PEL (e.g. same-generation active processing).
	ClaimOutcomeKeepPending
)

// ClaimResult is returned by JobExecutionStore.ClaimJob.
type ClaimResult struct {
	Outcome        ClaimOutcome
	Reason         string
	Job            domain.Job
	AttemptNumber  int
	LeaseToken     string
	LeaseExpiresAt time.Time
	StartedAt      time.Time
}

// FinishResult carries authoritative MySQL commit timestamps for post-commit logging (§9.2, §16.4).
type FinishResult struct {
	FinishedAt time.Time
	DurationMS int64
	NextRunAt  *time.Time
}

// JobExecutionStore manages worker conditional claim, heartbeat, and guarded finalization in MySQL (§9.2).
type JobExecutionStore interface {
	ClaimJob(ctx context.Context, jobID, queue string, enqueueSeq int64, workerID, leaseToken string, leaseTTL time.Duration) (ClaimResult, error)
	Heartbeat(ctx context.Context, jobID, leaseToken string, leaseTTL time.Duration) (time.Time, error)
	FinishCompleted(ctx context.Context, jobID string, attemptNumber int, leaseToken string, resultJSON []byte, startedAt time.Time) (FinishResult, error)
	FinishRetry(ctx context.Context, jobID string, attemptNumber int, leaseToken, errCode, errMsg string, retryDelay time.Duration, startedAt time.Time) (FinishResult, error)
	FinishDead(ctx context.Context, jobID string, attemptNumber int, leaseToken, errCode, errMsg string, startedAt time.Time) (FinishResult, error)
}
