package domain

import "time"

// Job represents the durable job entity in MySQL (§6.1, §7.2).
type Job struct {
	ID               string
	ClientID         string
	Queue            string
	Type             string
	Payload          string // Raw validated UTF-8 JSON text (numeric tokens preserved)
	PayloadVersion   uint16
	Result           []byte // Nullable JSON summary
	Status           JobStatus
	Attempts         int
	MaxAttempts      int
	EnqueueSeq       int64
	ScheduledAt      *time.Time
	StartedAt        *time.Time
	CompletedAt      *time.Time
	LeaseOwner       *string
	LeaseToken       *string
	LeaseExpiresAt   *time.Time
	IdempotencyKey   *string
	RequestHash      *string
	LastErrorCode    *string
	LastErrorMessage *string
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// CanClaim checks domain invariants for claiming a queued job at a given generation (§6.3).
func (j Job) CanClaim(enqueueSeq int64) bool {
	return j.Status == JobStatusQueued && j.EnqueueSeq == enqueueSeq && j.Attempts < j.MaxAttempts
}

// Attempt represents one execution attempt of a job (§7.3).
type Attempt struct {
	ID            int64
	JobID         string
	AttemptNumber int
	WorkerID      string
	LeaseToken    string
	Status        AttemptStatus
	ErrorCode     *string
	ErrorMessage  *string
	StartedAt     time.Time
	FinishedAt    *time.Time
	DurationMS    *int64
	CreatedAt     time.Time
}

// OutboxEvent represents a transactional outbox publish intent (§7.4).
type OutboxEvent struct {
	ID                string
	JobID             string
	EnqueueSeq        int64
	EventType         string
	Status            OutboxStatus
	AvailableAt       time.Time
	PublishedAt       *time.Time
	PublishedStreamID *string
	LeaseOwner        *string
	LeaseToken        *string
	LeaseExpiresAt    *time.Time
	PublishAttempts   int
	LastError         *string
	CreatedAt         time.Time
	UpdatedAt         time.Time
}
