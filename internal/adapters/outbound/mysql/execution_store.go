package mysql

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/lathief/Antriaga/internal/application/ports"
	"github.com/lathief/Antriaga/internal/domain"
)

// JobExecutionStore implements ports.JobExecutionStore using pure database/sql (ADR-0002, §9.2).
// Lock order invariant: every transaction touching jobs and job_attempts locks the jobs row first.
type JobExecutionStore struct {
	db *sql.DB
}

// NewJobExecutionStore creates a JobExecutionStore backed by db.
func NewJobExecutionStore(db *sql.DB) *JobExecutionStore {
	return &JobExecutionStore{db: db}
}

// ClaimJob atomically locks the job row, samples MySQL UTC_TIMESTAMP(3) after acquiring the lock,
// classifies stale/terminal/retrying deliveries per §8.4, or claims queued jobs and inserts an active attempt (§9.2).
func (s *JobExecutionStore) ClaimJob(
	ctx context.Context,
	jobID, queue string,
	enqueueSeq int64,
	workerID, leaseToken string,
	leaseTTL time.Duration,
) (res ports.ClaimResult, retErr error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return ports.ClaimResult{}, err
	}
	defer func() {
		if retErr != nil {
			_ = tx.Rollback()
		}
	}()

	row := tx.QueryRowContext(ctx,
		`SELECT `+jobSelectColumns+` FROM jobs WHERE id = ? FOR UPDATE`,
		jobID,
	)
	job, err := scanJob(row)
	if err != nil {
		if errors.Is(err, domain.ErrJobNotFound) {
			_ = tx.Rollback()
			return ports.ClaimResult{Outcome: ports.ClaimOutcomeSafeAck, Reason: "job_not_found"}, nil
		}
		return ports.ClaimResult{}, err
	}

	// Sample MySQL UTC time in a separate statement after obtaining the row lock (§9.2).
	dbNow, err := QueryUTCNow(ctx, tx)
	if err != nil {
		return ports.ClaimResult{}, err
	}

	// Check §8.4 safe-to-ACK conditions before attempting a claim.
	if job.Queue != queue {
		_ = tx.Rollback()
		return ports.ClaimResult{Outcome: ports.ClaimOutcomeSafeAck, Reason: "queue_mismatch", Job: *job}, nil
	}
	if job.Status.IsTerminal() {
		_ = tx.Rollback()
		return ports.ClaimResult{Outcome: ports.ClaimOutcomeSafeAck, Reason: "job_terminal", Job: *job}, nil
	}
	if enqueueSeq < job.EnqueueSeq {
		_ = tx.Rollback()
		return ports.ClaimResult{Outcome: ports.ClaimOutcomeSafeAck, Reason: "stale_generation", Job: *job}, nil
	}
	if job.Status == domain.JobStatusRetrying && job.EnqueueSeq == enqueueSeq && job.ScheduledAt != nil {
		// §8.4: retrying job with same generation and stored schedule is safe to ACK without altering schedule or creating outbox.
		_ = tx.Rollback()
		return ports.ClaimResult{Outcome: ports.ClaimOutcomeSafeAck, Reason: "retry_already_scheduled", Job: *job}, nil
	}

	// §9.2: repair queued job whose attempts are already exhausted so it never hangs.
	if job.Status == domain.JobStatusQueued && job.EnqueueSeq == enqueueSeq && job.Attempts >= job.MaxAttempts {
		_, err := tx.ExecContext(ctx, `
			UPDATE jobs
			SET status = 'dead',
			    completed_at = ?,
			    lease_owner = NULL,
			    lease_token = NULL,
			    lease_expires_at = NULL,
			    last_error_code = COALESCE(last_error_code, 'MAX_ATTEMPTS_EXHAUSTED'),
			    last_error_message = COALESCE(last_error_message, 'maximum retry attempts exhausted'),
			    updated_at = ?
			WHERE id = ? AND status = 'queued' AND enqueue_seq = ? AND attempts >= max_attempts
		`, dbNow, dbNow, job.ID, enqueueSeq)
		if err != nil {
			return ports.ClaimResult{}, err
		}
		if err := tx.Commit(); err != nil {
			return ports.ClaimResult{}, err
		}
		job.Status = domain.JobStatusDead
		return ports.ClaimResult{Outcome: ports.ClaimOutcomeSafeAck, Reason: "repaired_exhausted_dead", Job: *job}, nil
	}

	// Same-generation processing or unexpected state: keep in PEL for worker or reaper (§8.4).
	if !job.CanClaim(enqueueSeq) {
		_ = tx.Rollback()
		return ports.ClaimResult{Outcome: ports.ClaimOutcomeKeepPending, Reason: "not_claimable", Job: *job}, nil
	}

	leaseExpiresAt := dbNow.Add(leaseTTL).UTC()
	updateRes, err := tx.ExecContext(ctx, `
		UPDATE jobs
		SET status = 'processing',
		    attempts = attempts + 1,
		    lease_owner = ?,
		    lease_token = ?,
		    lease_expires_at = ?,
		    started_at = ?,
		    updated_at = ?
		WHERE id = ?
		  AND status = 'queued'
		  AND enqueue_seq = ?
		  AND attempts < max_attempts
	`, workerID, leaseToken, leaseExpiresAt, dbNow, dbNow, job.ID, enqueueSeq)
	if err != nil {
		return ports.ClaimResult{}, err
	}
	affected, err := updateRes.RowsAffected()
	if err != nil {
		return ports.ClaimResult{}, err
	}
	if affected != 1 {
		_ = tx.Rollback()
		return ports.ClaimResult{Outcome: ports.ClaimOutcomeKeepPending, Reason: "cas_claim_missed", Job: *job}, nil
	}

	attemptNumber := job.Attempts + 1
	_, err = tx.ExecContext(ctx, `
		INSERT INTO job_attempts (
			job_id, attempt_number, worker_id, lease_token, status, started_at, created_at
		) VALUES (?, ?, ?, ?, 'processing', ?, ?)
	`, job.ID, attemptNumber, workerID, leaseToken, dbNow, dbNow)
	if err != nil {
		return ports.ClaimResult{}, err
	}

	if err := tx.Commit(); err != nil {
		return ports.ClaimResult{}, err
	}

	job.Status = domain.JobStatusProcessing
	job.Attempts = attemptNumber
	job.LeaseOwner = &workerID
	job.LeaseToken = &leaseToken
	job.LeaseExpiresAt = &leaseExpiresAt
	job.StartedAt = &dbNow
	job.UpdatedAt = dbNow

	return ports.ClaimResult{
		Outcome:        ports.ClaimOutcomeClaimed,
		Job:            *job,
		AttemptNumber:  attemptNumber,
		LeaseToken:     leaseToken,
		LeaseExpiresAt: leaseExpiresAt,
		StartedAt:      dbNow,
	}, nil
}

// Heartbeat extends an active processing lease using post-lock MySQL UTC_TIMESTAMP(3) (§9.2).
// Eligibility is validated on the locked row so two same-millisecond heartbeats never falsely report ErrLostLease.
func (s *JobExecutionStore) Heartbeat(ctx context.Context, jobID, leaseToken string, leaseTTL time.Duration) (nextExpiry time.Time, retErr error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return time.Time{}, err
	}
	defer func() {
		if retErr != nil {
			_ = tx.Rollback()
		}
	}()

	var (
		status         string
		currentToken   sql.NullString
		leaseExpiresAt sql.NullTime
	)
	err = tx.QueryRowContext(ctx, `
		SELECT status, lease_token, lease_expires_at
		FROM jobs
		WHERE id = ?
		FOR UPDATE
	`, jobID).Scan(&status, &currentToken, &leaseExpiresAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return time.Time{}, domain.ErrLostLease
		}
		return time.Time{}, err
	}

	dbNow, err := QueryUTCNow(ctx, tx)
	if err != nil {
		return time.Time{}, err
	}

	// Strict boundary (§9.2): lease_expires_at == db_now is already expired.
	if domain.JobStatus(status) != domain.JobStatusProcessing ||
		!currentToken.Valid || currentToken.String != leaseToken ||
		!leaseExpiresAt.Valid || !leaseExpiresAt.Time.UTC().After(dbNow) {
		return time.Time{}, domain.ErrLostLease
	}

	nextExpiry = dbNow.Add(leaseTTL).UTC()
	_, err = tx.ExecContext(ctx, `
		UPDATE jobs
		SET lease_expires_at = ?,
		    updated_at = ?
		WHERE id = ?
		  AND status = 'processing'
		  AND lease_token = ?
		  AND lease_expires_at > ?
	`, nextExpiry, dbNow, jobID, leaseToken, dbNow)
	if err != nil {
		return time.Time{}, err
	}

	if err := tx.Commit(); err != nil {
		return time.Time{}, err
	}
	return nextExpiry, nil
}

// FinishCompleted atomically transitions an actively leased job to completed and closes its attempt (§9.2).
func (s *JobExecutionStore) FinishCompleted(
	ctx context.Context,
	jobID string,
	attemptNumber int,
	leaseToken string,
	resultJSON []byte,
	startedAt time.Time,
) (ports.FinishResult, error) {
	return s.finishWithGuard(ctx, jobID, attemptNumber, leaseToken, startedAt, func(tx *sql.Tx, dbNow time.Time, durationMS int64) (ports.FinishResult, error) {
		var resultArg any
		if len(resultJSON) > 0 {
			resultArg = string(resultJSON)
		}
		res, err := tx.ExecContext(ctx, `
			UPDATE jobs
			SET status = 'completed',
			    result = ?,
			    completed_at = ?,
			    lease_owner = NULL,
			    lease_token = NULL,
			    lease_expires_at = NULL,
			    last_error_code = NULL,
			    last_error_message = NULL,
			    updated_at = ?
			WHERE id = ?
			  AND status = 'processing'
			  AND lease_token = ?
			  AND lease_expires_at > ?
		`, resultArg, dbNow, dbNow, jobID, leaseToken, dbNow)
		if err != nil {
			return ports.FinishResult{}, err
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return ports.FinishResult{}, err
		}
		if affected != 1 {
			return ports.FinishResult{}, domain.ErrLostLease
		}

		attRes, err := tx.ExecContext(ctx, `
			UPDATE job_attempts
			SET status = 'completed',
			    error_code = NULL,
			    error_message = NULL,
			    finished_at = ?,
			    duration_ms = ?
			WHERE job_id = ?
			  AND attempt_number = ?
			  AND lease_token = ?
			  AND status = 'processing'
		`, dbNow, durationMS, jobID, attemptNumber, leaseToken)
		if err != nil {
			return ports.FinishResult{}, err
		}
		attAffected, err := attRes.RowsAffected()
		if err != nil {
			return ports.FinishResult{}, err
		}
		if attAffected != 1 {
			return ports.FinishResult{}, domain.ErrLostLease
		}

		return ports.FinishResult{FinishedAt: dbNow, DurationMS: durationMS}, nil
	})
}

// FinishRetry atomically transitions an actively leased job to retrying with scheduled_at and closes its attempt (§9.2).
func (s *JobExecutionStore) FinishRetry(
	ctx context.Context,
	jobID string,
	attemptNumber int,
	leaseToken, errCode, errMsg string,
	retryDelay time.Duration,
	startedAt time.Time,
) (ports.FinishResult, error) {
	return s.finishWithGuard(ctx, jobID, attemptNumber, leaseToken, startedAt, func(tx *sql.Tx, dbNow time.Time, durationMS int64) (ports.FinishResult, error) {
		nextRunAt := dbNow.Add(retryDelay).UTC()
		res, err := tx.ExecContext(ctx, `
			UPDATE jobs
			SET status = 'retrying',
			    scheduled_at = ?,
			    lease_owner = NULL,
			    lease_token = NULL,
			    lease_expires_at = NULL,
			    last_error_code = ?,
			    last_error_message = ?,
			    updated_at = ?
			WHERE id = ?
			  AND status = 'processing'
			  AND lease_token = ?
			  AND lease_expires_at > ?
		`, nextRunAt, errCode, errMsg, dbNow, jobID, leaseToken, dbNow)
		if err != nil {
			return ports.FinishResult{}, err
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return ports.FinishResult{}, err
		}
		if affected != 1 {
			return ports.FinishResult{}, domain.ErrLostLease
		}

		attRes, err := tx.ExecContext(ctx, `
			UPDATE job_attempts
			SET status = 'retryable_failed',
			    error_code = ?,
			    error_message = ?,
			    finished_at = ?,
			    duration_ms = ?
			WHERE job_id = ?
			  AND attempt_number = ?
			  AND lease_token = ?
			  AND status = 'processing'
		`, errCode, errMsg, dbNow, durationMS, jobID, attemptNumber, leaseToken)
		if err != nil {
			return ports.FinishResult{}, err
		}
		attAffected, err := attRes.RowsAffected()
		if err != nil {
			return ports.FinishResult{}, err
		}
		if attAffected != 1 {
			return ports.FinishResult{}, domain.ErrLostLease
		}

		return ports.FinishResult{FinishedAt: dbNow, DurationMS: durationMS, NextRunAt: &nextRunAt}, nil
	})
}

// FinishDead atomically transitions an actively leased job to dead and closes its attempt (§9.2).
func (s *JobExecutionStore) FinishDead(
	ctx context.Context,
	jobID string,
	attemptNumber int,
	leaseToken, errCode, errMsg string,
	startedAt time.Time,
) (ports.FinishResult, error) {
	return s.finishWithGuard(ctx, jobID, attemptNumber, leaseToken, startedAt, func(tx *sql.Tx, dbNow time.Time, durationMS int64) (ports.FinishResult, error) {
		res, err := tx.ExecContext(ctx, `
			UPDATE jobs
			SET status = 'dead',
			    completed_at = ?,
			    scheduled_at = NULL,
			    lease_owner = NULL,
			    lease_token = NULL,
			    lease_expires_at = NULL,
			    last_error_code = ?,
			    last_error_message = ?,
			    updated_at = ?
			WHERE id = ?
			  AND status = 'processing'
			  AND lease_token = ?
			  AND lease_expires_at > ?
		`, dbNow, errCode, errMsg, dbNow, jobID, leaseToken, dbNow)
		if err != nil {
			return ports.FinishResult{}, err
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return ports.FinishResult{}, err
		}
		if affected != 1 {
			return ports.FinishResult{}, domain.ErrLostLease
		}

		attRes, err := tx.ExecContext(ctx, `
			UPDATE job_attempts
			SET status = 'permanent_failed',
			    error_code = ?,
			    error_message = ?,
			    finished_at = ?,
			    duration_ms = ?
			WHERE job_id = ?
			  AND attempt_number = ?
			  AND lease_token = ?
			  AND status = 'processing'
		`, errCode, errMsg, dbNow, durationMS, jobID, attemptNumber, leaseToken)
		if err != nil {
			return ports.FinishResult{}, err
		}
		attAffected, err := attRes.RowsAffected()
		if err != nil {
			return ports.FinishResult{}, err
		}
		if attAffected != 1 {
			return ports.FinishResult{}, domain.ErrLostLease
		}

		return ports.FinishResult{FinishedAt: dbNow, DurationMS: durationMS}, nil
	})
}

func (s *JobExecutionStore) finishWithGuard(
	ctx context.Context,
	jobID string,
	attemptNumber int,
	leaseToken string,
	startedAt time.Time,
	fn func(tx *sql.Tx, dbNow time.Time, durationMS int64) (ports.FinishResult, error),
) (res ports.FinishResult, retErr error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return ports.FinishResult{}, err
	}
	defer func() {
		if retErr != nil {
			_ = tx.Rollback()
		}
	}()

	// Always lock the job row before reading UTC_TIMESTAMP(3) and before touching job_attempts (§9.2).
	var lockedID string
	if err := tx.QueryRowContext(ctx, `SELECT id FROM jobs WHERE id = ? FOR UPDATE`, jobID).Scan(&lockedID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ports.FinishResult{}, domain.ErrLostLease
		}
		return ports.FinishResult{}, err
	}

	dbNow, err := QueryUTCNow(ctx, tx)
	if err != nil {
		return ports.FinishResult{}, err
	}

	durationMS := dbNow.Sub(startedAt).Milliseconds()
	if durationMS < 0 {
		durationMS = 0
	}

	res, err = fn(tx, dbNow, durationMS)
	if err != nil {
		return ports.FinishResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return ports.FinishResult{}, err
	}
	return res, nil
}
