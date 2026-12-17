package ports

import (
	"context"
	"time"

	"github.com/lathief/Antriaga/internal/domain"
)

// ReleasedJob describes a scheduled or retrying job promoted to queued with an outbox event (§9.3).
type ReleasedJob struct {
	JobID          string
	Queue          string
	Type           string
	PreviousStatus domain.JobStatus
	EnqueueSeq     int64
	OutboxID       string
}

// SchedulerStore promotes due scheduled/retrying jobs to queued atomically with outbox creation (§9.3).
type SchedulerStore interface {
	ReleaseDueJobs(ctx context.Context, batchSize int, nextOutboxID func() (string, error)) ([]ReleasedJob, error)
}

// ReaperInspection is the read-only MySQL preflight snapshot before calling XCLAIM (§29.2).
type ReaperInspection struct {
	Found       bool
	Status      domain.JobStatus
	EnqueueSeq  int64
	HasSchedule bool
	LeaseActive bool
}

// ReaperRecoverOutcome classifies the locked MySQL recovery decision after XCLAIM (§8.4, §29.2).
type ReaperRecoverOutcome int

const (
	ReaperOutcomePreserveWorker ReaperRecoverOutcome = iota
	ReaperOutcomeSafeToAck
	ReaperOutcomeRecoveredRequeued
	ReaperOutcomeDead
	ReaperOutcomeNotFound
)

// ReaperRecoverResult returns the committed recovery outcome and safe metadata for logging/ACK.
type ReaperRecoverResult struct {
	Outcome        ReaperRecoverOutcome
	JobID          string
	Queue          string
	Type           string
	PreviousStatus domain.JobStatus
	NewEnqueueSeq  int64
	Attempts       int
	MaxAttempts    int
}

// ReaperStore handles read-only preflight inspection and locked recovery transitions for PEL entries (§29.2).
type ReaperStore interface {
	InspectForReaper(ctx context.Context, jobID string, messageSeq int64) (ReaperInspection, error)
	RecoverClaimedMessage(ctx context.Context, jobID string, messageSeq int64, nextOutboxID func() (string, error)) (ReaperRecoverResult, error)
}

// QueuedOutboxCandidate pairs a queued job with its current-generation outbox state (§29.4).
type QueuedOutboxCandidate struct {
	JobID             string
	Queue             string
	Type              string
	EnqueueSeq        int64
	OutboxFound       bool
	OutboxStatus      string
	PublishedStreamID string
}

// ReconcileOutcome classifies whether the reconciler emitted a new generation for a missing stream entry (§29.4).
type ReconcileOutcome int

const (
	ReconcileOutcomeSkipped ReconcileOutcome = iota
	ReconcileOutcomeRepublished
)

// ReconcileResult returns the result of a locked reconciler recheck and republish (§29.4).
type ReconcileResult struct {
	Outcome       ReconcileOutcome
	JobID         string
	Queue         string
	Type          string
	NewEnqueueSeq int64
}

// ReconcilerStore scans queued jobs and atomically bumps generation + outbox when Redis confirms loss (§29.4).
type ReconcilerStore interface {
	ListQueuedBatch(ctx context.Context, afterJobID string, limit int) ([]QueuedOutboxCandidate, error)
	RepublishMissingQueued(ctx context.Context, jobID string, expectedSeq int64, expectedStreamID string, nextOutboxID func() (string, error)) (ReconcileResult, error)
}

// PendingEntry represents a single Redis PEL item returned by XPENDING (§29.2).
type PendingEntry struct {
	StreamID   string
	Consumer   string
	Idle       time.Duration
	RetryCount int64
}

// ConsumerInfo represents a consumer entry returned by XINFO CONSUMERS.
type ConsumerInfo struct {
	Name    string
	Pending int64
	Idle    time.Duration
}

// StreamMaintenance provides Redis Streams inspection, guarded XCLAIM, XRANGE probe, and consumer cleanup (§29.2, §29.4).
type StreamMaintenance interface {
	EnsureGroups(ctx context.Context, queues []string) error
	PendingEntries(ctx context.Context, queue string, minIdle time.Duration, count int64) ([]PendingEntry, error)
	ClaimMessage(ctx context.Context, queue, consumer string, minIdle time.Duration, streamID string) (StreamMessage, bool, error)
	ProbeEntry(ctx context.Context, queue, streamID string) (StreamMessage, bool, error)
	Ack(ctx context.Context, queue, streamID string) error
	ListConsumers(ctx context.Context, queue string) ([]ConsumerInfo, error)
	DeleteConsumer(ctx context.Context, queue, consumer string) error
}
