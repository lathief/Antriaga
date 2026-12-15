package mysql

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/lathief/Antriaga/internal/application/ports"
	"github.com/lathief/Antriaga/internal/domain"
)

// OutboxStore implements ports.OutboxStore using pure database/sql (ADR-0002, §9.1).
type OutboxStore struct {
	db *sql.DB
}

// NewOutboxStore creates an OutboxStore backed by db.
func NewOutboxStore(db *sql.DB) *OutboxStore {
	return &OutboxStore{db: db}
}

// ClaimNext locks one due pending or expired publishing outbox row using FOR UPDATE OF o SKIP LOCKED,
// re-checks eligibility using MySQL UTC_TIMESTAMP(3) sampled after acquiring the lock, and commits a fresh lease token (§9.1).
func (s *OutboxStore) ClaimNext(ctx context.Context, owner, leaseToken string, leaseTTL time.Duration) (claim *ports.OutboxClaim, retErr error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, err
	}
	defer func() {
		if retErr != nil || claim == nil {
			_ = tx.Rollback()
		}
	}()

	var (
		id             string
		jobID          string
		queue          string
		enqueueSeq     int64
		status         string
		availableAt    time.Time
		leaseExpiresAt sql.NullTime
		attempts       int
	)
	err = tx.QueryRowContext(ctx, `
		SELECT o.id, o.job_id, j.queue, o.enqueue_seq, o.status, o.available_at, o.lease_expires_at, o.publish_attempts
		FROM outbox_events o
		INNER JOIN jobs j ON j.id = o.job_id
		WHERE (o.status = 'pending' AND o.available_at <= UTC_TIMESTAMP(3))
		   OR (o.status = 'publishing' AND o.lease_expires_at <= UTC_TIMESTAMP(3))
		ORDER BY o.available_at ASC, o.id ASC
		LIMIT 1
		FOR UPDATE OF o SKIP LOCKED
	`).Scan(&id, &jobID, &queue, &enqueueSeq, &status, &availableAt, &leaseExpiresAt, &attempts)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}

	// Sample MySQL UTC time in a separate statement after obtaining the row lock (§9.1).
	dbNow, err := QueryUTCNow(ctx, tx)
	if err != nil {
		return nil, err
	}

	availableAt = availableAt.UTC()
	eligible := false
	switch domain.OutboxStatus(status) {
	case domain.OutboxStatusPending:
		eligible = !availableAt.After(dbNow)
	case domain.OutboxStatusPublishing:
		eligible = leaseExpiresAt.Valid && !leaseExpiresAt.Time.UTC().After(dbNow)
	}
	if !eligible {
		return nil, nil
	}

	nextExpiry := dbNow.Add(leaseTTL).UTC()
	res, err := tx.ExecContext(ctx, `
		UPDATE outbox_events
		SET status = 'publishing',
		    lease_owner = ?,
		    lease_token = ?,
		    lease_expires_at = ?,
		    publish_attempts = publish_attempts + 1,
		    updated_at = ?
		WHERE id = ?
	`, owner, leaseToken, nextExpiry, dbNow, id)
	if err != nil {
		return nil, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return nil, err
	}
	if affected != 1 {
		return nil, nil
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}

	return &ports.OutboxClaim{
		EventID:         id,
		JobID:           jobID,
		Queue:           queue,
		EnqueueSeq:      enqueueSeq,
		LeaseToken:      leaseToken,
		PublishAttempts: attempts + 1,
	}, nil
}

// MarkPublished atomically transitions an active publishing claim to published with its Redis Stream ID (§9.1).
// Returns domain.ErrOutboxLeaseLost without mutating state if status, lease token, or expiry guard fails.
func (s *OutboxStore) MarkPublished(ctx context.Context, eventID, leaseToken, streamID string) (retErr error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return err
	}
	defer func() {
		if retErr != nil {
			_ = tx.Rollback()
		}
	}()

	var lockedID string
	if err := tx.QueryRowContext(ctx, `SELECT id FROM outbox_events WHERE id = ? FOR UPDATE`, eventID).Scan(&lockedID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.ErrOutboxLeaseLost
		}
		return err
	}

	dbNow, err := QueryUTCNow(ctx, tx)
	if err != nil {
		return err
	}

	res, err := tx.ExecContext(ctx, `
		UPDATE outbox_events
		SET status = 'published',
		    published_at = ?,
		    published_stream_id = ?,
		    lease_owner = NULL,
		    lease_token = NULL,
		    lease_expires_at = NULL,
		    last_error = NULL,
		    updated_at = ?
		WHERE id = ?
		  AND status = 'publishing'
		  AND lease_token = ?
		  AND lease_expires_at > ?
	`, dbNow, streamID, dbNow, eventID, leaseToken, dbNow)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected != 1 {
		return domain.ErrOutboxLeaseLost
	}

	return tx.Commit()
}

// MarkRetry returns an active publishing claim to pending with publish backoff (§9.1).
// Returns domain.ErrOutboxLeaseLost without mutating state if status, lease token, or expiry guard fails.
func (s *OutboxStore) MarkRetry(ctx context.Context, eventID, leaseToken string, backoff time.Duration, safeErr string) (retErr error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return err
	}
	defer func() {
		if retErr != nil {
			_ = tx.Rollback()
		}
	}()

	var lockedID string
	if err := tx.QueryRowContext(ctx, `SELECT id FROM outbox_events WHERE id = ? FOR UPDATE`, eventID).Scan(&lockedID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.ErrOutboxLeaseLost
		}
		return err
	}

	dbNow, err := QueryUTCNow(ctx, tx)
	if err != nil {
		return err
	}

	nextAvailable := dbNow.Add(backoff).UTC()
	res, err := tx.ExecContext(ctx, `
		UPDATE outbox_events
		SET status = 'pending',
		    available_at = ?,
		    lease_owner = NULL,
		    lease_token = NULL,
		    lease_expires_at = NULL,
		    last_error = ?,
		    updated_at = ?
		WHERE id = ?
		  AND status = 'publishing'
		  AND lease_token = ?
		  AND lease_expires_at > ?
	`, nextAvailable, safeErr, dbNow, eventID, leaseToken, dbNow)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected != 1 {
		return domain.ErrOutboxLeaseLost
	}

	return tx.Commit()
}

// ObserveStats queries pending/publishing outbox counts per queue and oldest pending age in seconds (§16.10).
func (s *OutboxStore) ObserveStats(ctx context.Context) (ports.OutboxStats, error) {
	stats := ports.OutboxStats{
		PendingByQueue: make(map[string]int64),
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT j.queue, COUNT(*)
		FROM outbox_events o
		INNER JOIN jobs j ON j.id = o.job_id
		WHERE o.status IN ('pending', 'publishing')
		GROUP BY j.queue
	`)
	if err != nil {
		return stats, err
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var queue string
		var cnt int64
		if err := rows.Scan(&queue, &cnt); err != nil {
			return stats, err
		}
		stats.PendingByQueue[queue] = cnt
	}
	if err := rows.Err(); err != nil {
		return stats, err
	}

	var oldestSec sql.NullFloat64
	err = s.db.QueryRowContext(ctx, `
		SELECT GREATEST(0, TIMESTAMPDIFF(MICROSECOND, MIN(created_at), UTC_TIMESTAMP(3)) / 1000000.0)
		FROM outbox_events
		WHERE status IN ('pending', 'publishing')
	`).Scan(&oldestSec)
	if err != nil {
		return stats, err
	}
	if oldestSec.Valid {
		stats.OldestPendingSeconds = oldestSec.Float64
	}
	return stats, nil
}
