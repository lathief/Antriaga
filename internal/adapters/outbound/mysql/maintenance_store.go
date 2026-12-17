package mysql

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/lathief/Antriaga/internal/application/ports"
	"github.com/lathief/Antriaga/internal/domain"
)

// MaintenanceStore implements SchedulerStore, ReaperStore, and ReconcilerStore using pure database/sql (§9.3, §29).
type MaintenanceStore struct {
	db *sql.DB
}

// NewMaintenanceStore creates a new MySQL maintenance store.
func NewMaintenanceStore(db *sql.DB) *MaintenanceStore {
	return &MaintenanceStore{db: db}
}

// ReleaseDueJobs atomically promotes due scheduled/retrying jobs to queued and inserts pending outbox events (§9.3).
func (s *MaintenanceStore) ReleaseDueJobs(
	ctx context.Context,
	batchSize int,
	nextOutboxID func() (string, error),
) ([]ports.ReleasedJob, error) {
	if batchSize <= 0 {
		batchSize = 100
	}

	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, fmt.Errorf("begin scheduler tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	rows, err := tx.QueryContext(ctx, `
		SELECT id, queue, type, status, enqueue_seq
		FROM jobs
		WHERE status IN (?, ?)
		  AND scheduled_at <= UTC_TIMESTAMP(3)
		ORDER BY scheduled_at, id
		LIMIT ?
		FOR UPDATE SKIP LOCKED`,
		string(domain.JobStatusScheduled),
		string(domain.JobStatusRetrying),
		batchSize,
	)
	if err != nil {
		return nil, fmt.Errorf("query due jobs: %w", err)
	}

	type candidate struct {
		id         string
		queue      string
		jobType    string
		status     string
		enqueueSeq int64
	}
	var candidates []candidate
	for rows.Next() {
		var c candidate
		if scanErr := rows.Scan(&c.id, &c.queue, &c.jobType, &c.status, &c.enqueueSeq); scanErr != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("scan due job: %w", scanErr)
		}
		candidates = append(candidates, c)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, fmt.Errorf("iterate due jobs: %w", err)
	}
	_ = rows.Close()

	if len(candidates) == 0 {
		if err := tx.Commit(); err != nil {
			return nil, fmt.Errorf("commit empty scheduler tx: %w", err)
		}
		return nil, nil
	}

	var dbNow time.Time
	if err := tx.QueryRowContext(ctx, `SELECT UTC_TIMESTAMP(3)`).Scan(&dbNow); err != nil {
		return nil, fmt.Errorf("sample db_now after scheduler locks: %w", err)
	}

	released := make([]ports.ReleasedJob, 0, len(candidates))
	for _, c := range candidates {
		newSeq := c.enqueueSeq + 1
		res, err := tx.ExecContext(ctx, `
			UPDATE jobs
			SET status = ?, scheduled_at = NULL, enqueue_seq = ?, updated_at = ?
			WHERE id = ? AND status IN (?, ?) AND enqueue_seq = ?`,
			string(domain.JobStatusQueued),
			newSeq,
			dbNow,
			c.id,
			string(domain.JobStatusScheduled),
			string(domain.JobStatusRetrying),
			c.enqueueSeq,
		)
		if err != nil {
			return nil, fmt.Errorf("promote due job %s: %w", c.id, err)
		}
		affected, _ := res.RowsAffected()
		if affected == 0 {
			continue
		}

		outboxID, err := nextOutboxID()
		if err != nil {
			return nil, fmt.Errorf("generate outbox id: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO outbox_events (
				id, job_id, enqueue_seq, event_type, status, available_at, created_at, updated_at
			) VALUES (?, ?, ?, 'job.ready', 'pending', ?, ?, ?)`,
			outboxID, c.id, newSeq, dbNow, dbNow, dbNow,
		); err != nil {
			return nil, fmt.Errorf("insert scheduler outbox for %s: %w", c.id, err)
		}

		released = append(released, ports.ReleasedJob{
			JobID:          c.id,
			Queue:          c.queue,
			Type:           c.jobType,
			PreviousStatus: domain.JobStatus(c.status),
			EnqueueSeq:     newSeq,
			OutboxID:       outboxID,
		})
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit scheduler tx: %w", err)
	}
	return released, nil
}

// InspectForReaper performs a read-only preflight check of job state and DB lease before calling XCLAIM (§29.2).
func (s *MaintenanceStore) InspectForReaper(ctx context.Context, jobID string, _ int64) (ports.ReaperInspection, error) {
	var status string
	var enqueueSeq int64
	var hasSchedule bool
	var leaseActive bool

	err := s.db.QueryRowContext(ctx, `
		SELECT
			status,
			enqueue_seq,
			scheduled_at IS NOT NULL,
			CASE
				WHEN lease_expires_at IS NOT NULL AND lease_expires_at > UTC_TIMESTAMP(3) THEN 1
				ELSE 0
			END
		FROM jobs
		WHERE id = ?`, jobID,
	).Scan(&status, &enqueueSeq, &hasSchedule, &leaseActive)
	if errors.Is(err, sql.ErrNoRows) {
		return ports.ReaperInspection{Found: false}, nil
	}
	if err != nil {
		return ports.ReaperInspection{}, fmt.Errorf("inspect job for reaper: %w", err)
	}
	return ports.ReaperInspection{
		Found:       true,
		Status:      domain.JobStatus(status),
		EnqueueSeq:  enqueueSeq,
		HasSchedule: hasSchedule,
		LeaseActive: leaseActive,
	}, nil
}

// RecoverClaimedMessage locks the job row, samples UTC_TIMESTAMP(3), and applies §8.4 and §29.2 recovery rules.
func (s *MaintenanceStore) RecoverClaimedMessage(
	ctx context.Context,
	jobID string,
	messageSeq int64,
	nextOutboxID func() (string, error),
) (ports.ReaperRecoverResult, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return ports.ReaperRecoverResult{}, fmt.Errorf("begin reaper recovery tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var (
		queue          string
		jobType        string
		statusRaw      string
		attempts       int
		maxAttempts    int
		enqueueSeq     int64
		hasSchedule    bool
		leaseToken     sql.NullString
		leaseExpiresAt sql.NullTime
	)
	err = tx.QueryRowContext(ctx, `
		SELECT
			queue, type, status, attempts, max_attempts, enqueue_seq,
			scheduled_at IS NOT NULL, lease_token, lease_expires_at
		FROM jobs
		WHERE id = ?
		FOR UPDATE`, jobID,
	).Scan(
		&queue, &jobType, &statusRaw, &attempts, &maxAttempts, &enqueueSeq,
		&hasSchedule, &leaseToken, &leaseExpiresAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return ports.ReaperRecoverResult{
			Outcome: ports.ReaperOutcomeNotFound,
			JobID:   jobID,
		}, nil
	}
	if err != nil {
		return ports.ReaperRecoverResult{}, fmt.Errorf("lock job for reaper recovery: %w", err)
	}

	var dbNow time.Time
	if err := tx.QueryRowContext(ctx, `SELECT UTC_TIMESTAMP(3)`).Scan(&dbNow); err != nil {
		return ports.ReaperRecoverResult{}, fmt.Errorf("sample db_now after reaper lock: %w", err)
	}

	status := domain.JobStatus(statusRaw)
	base := ports.ReaperRecoverResult{
		JobID:          jobID,
		Queue:          queue,
		Type:           jobType,
		PreviousStatus: status,
		Attempts:       attempts,
		MaxAttempts:    maxAttempts,
	}

	// §8.4: terminal, older generation, or retrying with same generation and stored schedule -> ACK without DB mutation.
	if status.IsTerminal() || enqueueSeq > messageSeq || (status == domain.JobStatusRetrying && enqueueSeq == messageSeq && hasSchedule) {
		if err := tx.Commit(); err != nil {
			return ports.ReaperRecoverResult{}, fmt.Errorf("commit reaper ack-only tx: %w", err)
		}
		base.Outcome = ports.ReaperOutcomeSafeToAck
		return base, nil
	}

	if enqueueSeq < messageSeq {
		base.Outcome = ports.ReaperOutcomePreserveWorker
		return base, nil
	}

	switch status {
	case domain.JobStatusQueued:
		// §29.2: abandoned PEL message for queued job -> bump generation + new outbox without consuming an attempt.
		newSeq := enqueueSeq + 1
		res, err := tx.ExecContext(ctx, `
			UPDATE jobs
			SET enqueue_seq = ?, updated_at = ?
			WHERE id = ? AND status = ? AND enqueue_seq = ?`,
			newSeq, dbNow, jobID, string(domain.JobStatusQueued), enqueueSeq,
		)
		if err != nil {
			return ports.ReaperRecoverResult{}, fmt.Errorf("bump queued generation: %w", err)
		}
		if affected, _ := res.RowsAffected(); affected == 0 {
			base.Outcome = ports.ReaperOutcomePreserveWorker
			return base, nil
		}
		outboxID, err := nextOutboxID()
		if err != nil {
			return ports.ReaperRecoverResult{}, fmt.Errorf("generate outbox id for queued recovery: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO outbox_events (
				id, job_id, enqueue_seq, event_type, status, available_at, created_at, updated_at
			) VALUES (?, ?, ?, 'job.ready', 'pending', ?, ?, ?)`,
			outboxID, jobID, newSeq, dbNow, dbNow, dbNow,
		); err != nil {
			return ports.ReaperRecoverResult{}, fmt.Errorf("insert outbox for queued recovery: %w", err)
		}
		if err := tx.Commit(); err != nil {
			return ports.ReaperRecoverResult{}, fmt.Errorf("commit queued recovery tx: %w", err)
		}
		base.Outcome = ports.ReaperOutcomeRecoveredRequeued
		base.NewEnqueueSeq = newSeq
		return base, nil

	case domain.JobStatusProcessing:
		// §29.2: active lease (lease_expires_at > db_now) must be preserved without requeue or ACK.
		if leaseExpiresAt.Valid && leaseExpiresAt.Time.After(dbNow) {
			base.Outcome = ports.ReaperOutcomePreserveWorker
			return base, nil
		}

		// Close matching processing attempt as lease_expired (lock order: jobs -> job_attempts).
		if leaseToken.Valid && leaseToken.String != "" {
			if _, err := tx.ExecContext(ctx, `
				UPDATE job_attempts
				SET status = ?,
					error_code = 'LEASE_EXPIRED',
					error_message = 'worker lease expired before completion',
					finished_at = ?,
					duration_ms = GREATEST(0, TIMESTAMPDIFF(MICROSECOND, started_at, ?) DIV 1000)
				WHERE job_id = ? AND lease_token = ? AND status = ?`,
				string(domain.AttemptStatusLeaseExpired),
				dbNow, dbNow,
				jobID, leaseToken.String, string(domain.AttemptStatusProcessing),
			); err != nil {
				return ports.ReaperRecoverResult{}, fmt.Errorf("close expired attempt: %w", err)
			}
		}

		if attempts < maxAttempts {
			newSeq := enqueueSeq + 1
			res, err := tx.ExecContext(ctx, `
				UPDATE jobs
				SET status = ?,
					enqueue_seq = ?,
					lease_owner = NULL,
					lease_token = NULL,
					lease_expires_at = NULL,
					last_error_code = 'LEASE_EXPIRED',
					last_error_message = 'worker lease expired before completion',
					updated_at = ?
				WHERE id = ? AND status = ? AND enqueue_seq = ?`,
				string(domain.JobStatusQueued),
				newSeq,
				dbNow,
				jobID, string(domain.JobStatusProcessing), enqueueSeq,
			)
			if err != nil {
				return ports.ReaperRecoverResult{}, fmt.Errorf("requeue expired job: %w", err)
			}
			if affected, _ := res.RowsAffected(); affected == 0 {
				base.Outcome = ports.ReaperOutcomePreserveWorker
				return base, nil
			}
			outboxID, err := nextOutboxID()
			if err != nil {
				return ports.ReaperRecoverResult{}, fmt.Errorf("generate outbox id for expired recovery: %w", err)
			}
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO outbox_events (
					id, job_id, enqueue_seq, event_type, status, available_at, created_at, updated_at
				) VALUES (?, ?, ?, 'job.ready', 'pending', ?, ?, ?)`,
				outboxID, jobID, newSeq, dbNow, dbNow, dbNow,
			); err != nil {
				return ports.ReaperRecoverResult{}, fmt.Errorf("insert outbox for expired recovery: %w", err)
			}
			if err := tx.Commit(); err != nil {
				return ports.ReaperRecoverResult{}, fmt.Errorf("commit expired recovery tx: %w", err)
			}
			base.Outcome = ports.ReaperOutcomeRecoveredRequeued
			base.NewEnqueueSeq = newSeq
			return base, nil
		}

		// Attempts exhausted -> transition directly to dead without creating a new outbox event.
		res, err := tx.ExecContext(ctx, `
			UPDATE jobs
			SET status = ?,
				completed_at = ?,
				lease_owner = NULL,
				lease_token = NULL,
				lease_expires_at = NULL,
				last_error_code = 'LEASE_EXPIRED',
				last_error_message = 'worker lease expired and max attempts reached',
				updated_at = ?
			WHERE id = ? AND status = ? AND enqueue_seq = ?`,
			string(domain.JobStatusDead),
			dbNow, dbNow,
			jobID, string(domain.JobStatusProcessing), enqueueSeq,
		)
		if err != nil {
			return ports.ReaperRecoverResult{}, fmt.Errorf("mark expired job dead: %w", err)
		}
		if affected, _ := res.RowsAffected(); affected == 0 {
			base.Outcome = ports.ReaperOutcomePreserveWorker
			return base, nil
		}
		if err := tx.Commit(); err != nil {
			return ports.ReaperRecoverResult{}, fmt.Errorf("commit expired dead tx: %w", err)
		}
		base.Outcome = ports.ReaperOutcomeDead
		return base, nil

	default:
		base.Outcome = ports.ReaperOutcomePreserveWorker
		return base, nil
	}
}

// ListQueuedBatch returns a bounded cursor-ordered batch of queued jobs with their current-generation outbox state (§29.4).
func (s *MaintenanceStore) ListQueuedBatch(ctx context.Context, afterJobID string, limit int) ([]ports.QueuedOutboxCandidate, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT
			j.id, j.queue, j.type, j.enqueue_seq,
			o.status, COALESCE(o.published_stream_id, '')
		FROM jobs j
		LEFT JOIN outbox_events o
			ON o.job_id = j.id AND o.enqueue_seq = j.enqueue_seq
		WHERE j.status = ? AND j.id > ?
		ORDER BY j.id ASC
		LIMIT ?`,
		string(domain.JobStatusQueued), afterJobID, limit,
	)
	if err != nil {
		return nil, fmt.Errorf("list queued jobs for reconciler: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []ports.QueuedOutboxCandidate
	for rows.Next() {
		var (
			c            ports.QueuedOutboxCandidate
			outboxStatus sql.NullString
		)
		if err := rows.Scan(&c.JobID, &c.Queue, &c.Type, &c.EnqueueSeq, &outboxStatus, &c.PublishedStreamID); err != nil {
			return nil, fmt.Errorf("scan queued candidate: %w", err)
		}
		if outboxStatus.Valid {
			c.OutboxFound = true
			c.OutboxStatus = outboxStatus.String
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate queued candidates: %w", err)
	}
	return out, nil
}

// RepublishMissingQueued locks job then outbox, rechecks state, and emits a new generation + outbox when confirmed missing (§29.4).
func (s *MaintenanceStore) RepublishMissingQueued(
	ctx context.Context,
	jobID string,
	expectedSeq int64,
	expectedStreamID string,
	nextOutboxID func() (string, error),
) (ports.ReconcileResult, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return ports.ReconcileResult{}, fmt.Errorf("begin reconciler tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var (
		queue      string
		jobType    string
		statusRaw  string
		enqueueSeq int64
	)
	err = tx.QueryRowContext(ctx, `
		SELECT queue, type, status, enqueue_seq
		FROM jobs
		WHERE id = ?
		FOR UPDATE`, jobID,
	).Scan(&queue, &jobType, &statusRaw, &enqueueSeq)
	if errors.Is(err, sql.ErrNoRows) {
		return ports.ReconcileResult{Outcome: ports.ReconcileOutcomeSkipped, JobID: jobID}, nil
	}
	if err != nil {
		return ports.ReconcileResult{}, fmt.Errorf("lock job in reconciler: %w", err)
	}
	if domain.JobStatus(statusRaw) != domain.JobStatusQueued || enqueueSeq != expectedSeq {
		return ports.ReconcileResult{Outcome: ports.ReconcileOutcomeSkipped, JobID: jobID}, nil
	}

	var (
		outboxStatus      string
		publishedStreamID sql.NullString
	)
	err = tx.QueryRowContext(ctx, `
		SELECT status, published_stream_id
		FROM outbox_events
		WHERE job_id = ? AND enqueue_seq = ?
		FOR UPDATE`, jobID, expectedSeq,
	).Scan(&outboxStatus, &publishedStreamID)
	if errors.Is(err, sql.ErrNoRows) {
		return ports.ReconcileResult{Outcome: ports.ReconcileOutcomeSkipped, JobID: jobID}, nil
	}
	if err != nil {
		return ports.ReconcileResult{}, fmt.Errorf("lock outbox in reconciler: %w", err)
	}
	if outboxStatus != "published" || !publishedStreamID.Valid || publishedStreamID.String != expectedStreamID {
		return ports.ReconcileResult{Outcome: ports.ReconcileOutcomeSkipped, JobID: jobID}, nil
	}

	var dbNow time.Time
	if err := tx.QueryRowContext(ctx, `SELECT UTC_TIMESTAMP(3)`).Scan(&dbNow); err != nil {
		return ports.ReconcileResult{}, fmt.Errorf("sample db_now in reconciler: %w", err)
	}

	newSeq := expectedSeq + 1
	if _, err := tx.ExecContext(ctx, `
		UPDATE jobs
		SET enqueue_seq = ?, updated_at = ?
		WHERE id = ? AND status = ? AND enqueue_seq = ?`,
		newSeq, dbNow, jobID, string(domain.JobStatusQueued), expectedSeq,
	); err != nil {
		return ports.ReconcileResult{}, fmt.Errorf("bump generation in reconciler: %w", err)
	}

	outboxID, err := nextOutboxID()
	if err != nil {
		return ports.ReconcileResult{}, fmt.Errorf("generate outbox id in reconciler: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO outbox_events (
			id, job_id, enqueue_seq, event_type, status, available_at, created_at, updated_at
		) VALUES (?, ?, ?, 'job.ready', 'pending', ?, ?, ?)`,
		outboxID, jobID, newSeq, dbNow, dbNow, dbNow,
	); err != nil {
		return ports.ReconcileResult{}, fmt.Errorf("insert outbox in reconciler: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return ports.ReconcileResult{}, fmt.Errorf("commit reconciler tx: %w", err)
	}

	return ports.ReconcileResult{
		Outcome:       ports.ReconcileOutcomeRepublished,
		JobID:         jobID,
		Queue:         queue,
		Type:          jobType,
		NewEnqueueSeq: newSeq,
	}, nil
}
