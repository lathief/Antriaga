package dto

import (
	"encoding/json"
	"time"

	"github.com/lathief/Antriaga/internal/domain"
)

// CreateJobRequest documents the POST /api/v1/jobs request body for Swaggo.
type CreateJobRequest struct {
	Type           string          `json:"type" binding:"required" example:"email.send"`
	Queue          string          `json:"queue,omitempty" example:"email"`
	PayloadVersion uint16          `json:"payload_version,omitempty" example:"1"`
	Payload        json.RawMessage `json:"payload" binding:"required" swaggertype:"object"`
	MaxAttempts    int             `json:"max_attempts,omitempty" example:"5"`
	ScheduledAt    *time.Time      `json:"scheduled_at,omitempty" example:"2030-01-01T00:00:00Z"`
}

// JobData represents the client-facing job DTO. Internal fields (lease_token, payload, request_hash) are omitted.
type JobData struct {
	ID             string          `json:"id" example:"019a9e11-330b-7e1e-bb8a-119511778801"`
	Queue          string          `json:"queue" example:"email"`
	Type           string          `json:"type" example:"email.send"`
	PayloadVersion uint16          `json:"payload_version" example:"1"`
	Status         string          `json:"status" example:"queued"`
	Attempts       int             `json:"attempts" example:"0"`
	MaxAttempts    int             `json:"max_attempts" example:"5"`
	ScheduledAt    *time.Time      `json:"scheduled_at,omitempty"`
	NextRunAt      *time.Time      `json:"next_run_at,omitempty"`
	StartedAt      *time.Time      `json:"started_at,omitempty"`
	CompletedAt    *time.Time      `json:"completed_at,omitempty"`
	Result         json.RawMessage `json:"result,omitempty" swaggertype:"object"`
	ErrorCode      *string         `json:"error_code,omitempty"`
	ErrorMessage   *string         `json:"error_message,omitempty"`
	CreatedAt      time.Time       `json:"created_at"`
	UpdatedAt      time.Time       `json:"updated_at"`
}

// JobResponse wraps a single JobData object.
type JobResponse struct {
	Data JobData `json:"data"`
}

// PaginationMeta contains list pagination metadata.
type PaginationMeta struct {
	Page  int   `json:"page" example:"1"`
	Limit int   `json:"limit" example:"20"`
	Total int64 `json:"total" example:"1"`
}

// JobListResponse wraps a paginated list of JobData.
type JobListResponse struct {
	Data []JobData      `json:"data"`
	Meta PaginationMeta `json:"meta"`
}

// AttemptData represents one execution attempt record without internal lease tokens.
type AttemptData struct {
	AttemptNumber int        `json:"attempt_number" example:"1"`
	Status        string     `json:"status" example:"completed"`
	ErrorCode     *string    `json:"error_code,omitempty"`
	ErrorMessage  *string    `json:"error_message,omitempty"`
	StartedAt     time.Time  `json:"started_at"`
	FinishedAt    *time.Time `json:"finished_at,omitempty"`
	DurationMS    *int64     `json:"duration_ms,omitempty"`
}

// AttemptListResponse wraps a flat list of attempts (max_attempts <= 10).
type AttemptListResponse struct {
	Data []AttemptData `json:"data"`
}

// HealthLiveResponse is returned by GET /health/live.
type HealthLiveResponse struct {
	Status string `json:"status" example:"ok"`
}

// HealthReadyDependencies reports readiness per infrastructure dependency.
type HealthReadyDependencies struct {
	MySQL string `json:"mysql" example:"ok"`
	Redis string `json:"redis" example:"ok"`
}

// HealthReadyResponse is returned by GET /health/ready.
type HealthReadyResponse struct {
	Status       string                  `json:"status" example:"ok"`
	Dependencies HealthReadyDependencies `json:"dependencies"`
}

// ErrorDetail describes a field-level validation error.
type ErrorDetail struct {
	Field  string `json:"field" example:"type"`
	Reason string `json:"reason" example:"unsupported job type"`
}

// ErrorBody matches the §12.5 error envelope.
type ErrorBody struct {
	Code      string        `json:"code" example:"UNSUPPORTED_JOB_TYPE"`
	Message   string        `json:"message" example:"job type is not supported"`
	RequestID string        `json:"request_id" example:"req-019a9e11"`
	Details   []ErrorDetail `json:"details,omitempty"`
}

// ErrorResponse wraps ErrorBody.
type ErrorResponse struct {
	Error ErrorBody `json:"error"`
}

// JobFromDomain maps a domain.Job to client-facing JobData (never exposing payload, lease_token, or request_hash).
func JobFromDomain(j domain.Job) JobData {
	d := JobData{
		ID:             j.ID,
		Queue:          j.Queue,
		Type:           j.Type,
		PayloadVersion: j.PayloadVersion,
		Status:         string(j.Status),
		Attempts:       j.Attempts,
		MaxAttempts:    j.MaxAttempts,
		ScheduledAt:    j.ScheduledAt,
		StartedAt:      j.StartedAt,
		CompletedAt:    j.CompletedAt,
		ErrorCode:      j.LastErrorCode,
		ErrorMessage:   j.LastErrorMessage,
		CreatedAt:      j.CreatedAt.UTC(),
		UpdatedAt:      j.UpdatedAt.UTC(),
	}
	if len(j.Result) > 0 {
		d.Result = json.RawMessage(j.Result)
	}
	if (j.Status == domain.JobStatusScheduled || j.Status == domain.JobStatusRetrying) && j.ScheduledAt != nil {
		t := j.ScheduledAt.UTC()
		d.NextRunAt = &t
	}
	return d
}

// AttemptFromDomain maps a domain.Attempt to client-facing AttemptData.
func AttemptFromDomain(a domain.Attempt) AttemptData {
	return AttemptData{
		AttemptNumber: a.AttemptNumber,
		Status:        string(a.Status),
		ErrorCode:     a.ErrorCode,
		ErrorMessage:  a.ErrorMessage,
		StartedAt:     a.StartedAt.UTC(),
		FinishedAt:    a.FinishedAt,
		DurationMS:    a.DurationMS,
	}
}
