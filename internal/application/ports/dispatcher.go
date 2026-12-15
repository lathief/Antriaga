package ports

import (
	"context"
	"time"
)

// OutboxClaim holds a claimed outbox row owned by a dispatcher instance with a fresh lease token (§9.1).
type OutboxClaim struct {
	EventID         string
	JobID           string
	Queue           string
	EnqueueSeq      int64
	LeaseToken      string
	PublishAttempts int
}

// OutboxStats holds low-cardinality outbox backlog observations for Prometheus metrics (§16.10).
type OutboxStats struct {
	PendingByQueue       map[string]int64
	OldestPendingSeconds float64
}

// OutboxStore handles transactional outbox claim, guarded publish finalization, and backlog metrics (§9.1).
type OutboxStore interface {
	ClaimNext(ctx context.Context, owner, leaseToken string, leaseTTL time.Duration) (*OutboxClaim, error)
	MarkPublished(ctx context.Context, eventID, leaseToken, streamID string) error
	MarkRetry(ctx context.Context, eventID, leaseToken string, backoff time.Duration, safeErr string) error
	ObserveStats(ctx context.Context) (OutboxStats, error)
}
