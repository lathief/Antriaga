package mysql

import (
	"context"

	"github.com/lathief/Antriaga/internal/domain"
)

// OutboxRepository implements ports.OutboxRepository using pure database/sql (ADR-0002).
type OutboxRepository struct {
	exec dbExecutor
}

// NewOutboxRepository creates an OutboxRepository bound to db or tx.
func NewOutboxRepository(exec dbExecutor) *OutboxRepository {
	return &OutboxRepository{exec: exec}
}

func (r *OutboxRepository) Insert(ctx context.Context, e domain.OutboxEvent) error {
	eventType := e.EventType
	if eventType == "" {
		eventType = "job.ready"
	}
	_, err := r.exec.ExecContext(ctx,
		`INSERT INTO outbox_events (
			id, job_id, enqueue_seq, event_type, status, available_at,
			published_at, published_stream_id, lease_owner, lease_token, lease_expires_at,
			publish_attempts, last_error, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		e.ID, e.JobID, e.EnqueueSeq, eventType, string(e.Status), e.AvailableAt.UTC(),
		nullableTime(e.PublishedAt), nullableString(e.PublishedStreamID),
		nullableString(e.LeaseOwner), nullableString(e.LeaseToken), nullableTime(e.LeaseExpiresAt),
		e.PublishAttempts, nullableString(e.LastError), e.CreatedAt.UTC(), e.UpdatedAt.UTC(),
	)
	return err
}

func (r *OutboxRepository) CountPendingGlobalBounded(ctx context.Context, limit int) (int, error) {
	var count int
	err := r.exec.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM (
			SELECT 1 FROM outbox_events
			WHERE status IN ('pending','publishing')
			LIMIT ?
		) AS pending_outbox`,
		limit,
	).Scan(&count)
	return count, err
}
