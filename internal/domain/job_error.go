package domain

import (
	"errors"
	"time"
)

// Domain sentinel errors (§11.3, §12.5).
var (
	ErrJobNotFound               = errors.New("job not found")
	ErrUnsupportedJobType        = errors.New("unsupported job type")
	ErrUnsupportedPayloadVersion = errors.New("unsupported payload version")
	ErrQueueMismatch             = errors.New("queue does not match job type")
	ErrInvalidTransition         = errors.New("invalid job state transition")
	ErrIdempotencyConflict       = errors.New("idempotency key conflict")
	ErrLostLease                 = errors.New("job execution lease lost")
	ErrOutboxLeaseLost           = errors.New("outbox lease lost")
	ErrInvalidJSON               = errors.New("invalid JSON request")
	ErrDuplicateJSONKey          = errors.New("duplicate JSON object key")
	ErrInvalidIdempotencyKey     = errors.New("invalid idempotency key")
	ErrInvalidSchedule           = errors.New("scheduled_at must be in the future")
	ErrValidationFailed          = errors.New("validation failed")
	ErrJobTypeNotAllowed         = errors.New("job type is not allowed for this client")
	ErrClientNotFound            = errors.New("client not found")
	ErrClientDisabled            = errors.New("client is disabled")
	ErrClientCodeConflict        = errors.New("client code already exists")
	ErrAPIKeyNotFound            = errors.New("api key not found")
	ErrInvalidAPIKey             = errors.New("invalid api key")
	ErrInsufficientScope         = errors.New("insufficient scope")
	ErrClientQueueLimitExceeded  = errors.New("client active job limit exceeded")
	ErrSystemBackpressure        = errors.New("system backpressure active")
)

// ValidationDetail describes a field-level validation error for 400/422 responses.
type ValidationDetail struct {
	Field  string `json:"field"`
	Reason string `json:"reason"`
}

// ValidationError carries structured per-field validation errors.
type ValidationError struct {
	Sentinel error
	Message  string
	Details  []ValidationDetail
}

func (e *ValidationError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	if e.Sentinel != nil {
		return e.Sentinel.Error()
	}
	return ErrValidationFailed.Error()
}

func (e *ValidationError) Unwrap() error {
	if e.Sentinel != nil {
		return e.Sentinel
	}
	return ErrValidationFailed
}

// ExecutionError is the handler contract error separating retryable vs permanent failures (Task 3 / §11.3).
type ExecutionError struct {
	Code       string
	Retryable  bool
	RetryAfter time.Duration // Optional hint from upstream HTTP 429 Retry-After
	SafeReason string        // Redacted, safe message persisted to attempts/logs
	Cause      error
}

func (e *ExecutionError) Error() string {
	if e.SafeReason != "" {
		return e.Code + ": " + e.SafeReason
	}
	return e.Code
}

func (e *ExecutionError) Unwrap() error { return e.Cause }
