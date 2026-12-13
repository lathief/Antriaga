package domain

// JobStatus represents the durable lifecycle state of a job (§6.2).
type JobStatus string

const (
	JobStatusScheduled  JobStatus = "scheduled"
	JobStatusQueued     JobStatus = "queued"
	JobStatusProcessing JobStatus = "processing"
	JobStatusRetrying   JobStatus = "retrying"
	JobStatusCompleted  JobStatus = "completed"
	JobStatusDead       JobStatus = "dead"
	JobStatusCancelled  JobStatus = "cancelled"
)

// IsValid reports whether s is a known JobStatus.
func (s JobStatus) IsValid() bool {
	switch s {
	case JobStatusScheduled, JobStatusQueued, JobStatusProcessing,
		JobStatusRetrying, JobStatusCompleted, JobStatusDead, JobStatusCancelled:
		return true
	default:
		return false
	}
}

// IsTerminal reports whether s is a terminal job state.
func (s JobStatus) IsTerminal() bool {
	return s == JobStatusCompleted || s == JobStatusDead || s == JobStatusCancelled
}

// IsActive reports whether s counts toward active outstanding job quotas (§28.2).
func (s JobStatus) IsActive() bool {
	return s == JobStatusScheduled || s == JobStatusQueued || s == JobStatusProcessing || s == JobStatusRetrying
}

// CanTransitionTo enforces the allowed state machine transitions (§6.2).
func (s JobStatus) CanTransitionTo(next JobStatus) bool {
	switch s {
	case JobStatusScheduled:
		return next == JobStatusQueued || next == JobStatusCancelled
	case JobStatusQueued:
		return next == JobStatusProcessing || next == JobStatusDead || next == JobStatusCancelled
	case JobStatusProcessing:
		return next == JobStatusCompleted || next == JobStatusRetrying || next == JobStatusDead || next == JobStatusQueued
	case JobStatusRetrying:
		return next == JobStatusQueued || next == JobStatusCancelled
	default:
		return false
	}
}

// AttemptStatus represents the status of an individual execution attempt (§7.3).
type AttemptStatus string

const (
	AttemptStatusProcessing      AttemptStatus = "processing"
	AttemptStatusCompleted       AttemptStatus = "completed"
	AttemptStatusRetryableFailed AttemptStatus = "retryable_failed"
	AttemptStatusPermanentFailed AttemptStatus = "permanent_failed"
	AttemptStatusLeaseExpired    AttemptStatus = "lease_expired"
)

// OutboxStatus represents the publication state of an outbox event (§7.4).
type OutboxStatus string

const (
	OutboxStatusPending    OutboxStatus = "pending"
	OutboxStatusPublishing OutboxStatus = "publishing"
	OutboxStatusPublished  OutboxStatus = "published"
)
