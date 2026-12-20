package handlers

import (
	"context"
	"errors"
	"strconv"

	"github.com/gofiber/fiber/v3"
	"github.com/lathief/Antriaga/internal/adapters/inbound/http/dto"
	"github.com/lathief/Antriaga/internal/adapters/inbound/http/middleware"
	"github.com/lathief/Antriaga/internal/application/jobs"
	"github.com/lathief/Antriaga/internal/domain"
	"github.com/lathief/Antriaga/internal/platform/metrics"
)

const (
	headerIdempotencyKey      = "Idempotency-Key"
	headerIdempotencyReplayed = "Idempotency-Replayed"
)

// JobCreator abstracts jobs.CreateService for handler testability.
type JobCreator interface {
	Execute(ctx context.Context, cmd jobs.CreateJobCommand) (jobs.CreateJobResult, error)
}

// JobQuerier abstracts jobs.QueryService for handler testability.
type JobQuerier interface {
	GetJob(ctx context.Context, principal domain.AuthPrincipal, jobID string) (domain.Job, error)
	ListJobs(ctx context.Context, principal domain.AuthPrincipal, q jobs.ListJobsQuery) (jobs.ListJobsResult, error)
	GetJobAttempts(ctx context.Context, principal domain.AuthPrincipal, jobID string) ([]domain.Attempt, error)
}

// JobsHandler serves /api/v1/jobs endpoints (§12.1).
type JobsHandler struct {
	creator JobCreator
	querier JobQuerier
	metrics *metrics.APIMetrics
}

// NewJobsHandler constructs a JobsHandler.
func NewJobsHandler(creator JobCreator, querier JobQuerier, m *metrics.APIMetrics) *JobsHandler {
	return &JobsHandler{
		creator: creator,
		querier: querier,
		metrics: m,
	}
}

// CreateJob handles POST /api/v1/jobs.
//
// @Summary Submit a background job
// @Description Persists an immediate (queued + outbox) or future scheduled job atomically in MySQL. Supports client-scoped Idempotency-Key deduplication.
// @Tags Jobs
// @Accept json
// @Produce json
// @Security ApiKeyAuth
// @Param Idempotency-Key header string false "Optional 1..150 printable ASCII key without spaces (case-sensitive, per client)"
// @Param X-Request-ID header string false "Optional 1..128 printable ASCII correlation ID (0x21..0x7E)"
// @Param request body dto.CreateJobRequest true "Job creation payload"
// @Success 202 {object} dto.JobResponse
// @Header 202 {string} Location "Relative URL of the created or replayed job (/api/v1/jobs/{id})"
// @Header 202 {string} Idempotency-Replayed "Present with value 'true' when returning an existing idempotent job"
// @Header 202 {string} X-Request-ID "Request correlation ID"
// @Failure 400 {object} dto.ErrorResponse
// @Failure 401 {object} dto.ErrorResponse
// @Failure 403 {object} dto.ErrorResponse
// @Failure 409 {object} dto.ErrorResponse
// @Failure 413 {object} dto.ErrorResponse
// @Failure 422 {object} dto.ErrorResponse
// @Failure 429 {object} dto.ErrorResponse
// @Failure 500 {object} dto.ErrorResponse
// @Failure 503 {object} dto.ErrorResponse
// @Router /api/v1/jobs [post]
func (h *JobsHandler) CreateJob(c fiber.Ctx) error {
	principal, ok := middleware.GetPrincipal(c)
	if !ok {
		return middleware.WriteError(c, fiber.StatusUnauthorized, "INVALID_API_KEY", "invalid or missing API key")
	}

	idempValues := c.Request().Header.PeekAll(headerIdempotencyKey)
	if len(idempValues) > 1 {
		h.recordRejection("invalid_request")
		return middleware.WriteError(c, fiber.StatusBadRequest, "INVALID_REQUEST", "multiple Idempotency-Key headers are not allowed",
			domain.ValidationDetail{Field: headerIdempotencyKey, Reason: "must appear at most once"})
	}
	var (
		hasIdempKey bool
		idempKey    string
	)
	if len(idempValues) == 1 {
		hasIdempKey = true
		idempKey = string(idempValues[0])
	}

	res, err := h.creator.Execute(c.Context(), jobs.CreateJobCommand{
		Principal:      principal,
		RawBody:        c.Body(),
		IdempotencyKey: idempKey,
		HasIdempKey:    hasIdempKey,
		RequestID:      middleware.GetRequestID(c),
	})
	if err != nil {
		return h.writeDomainError(c, err)
	}

	c.Set("Location", "/api/v1/jobs/"+res.Job.ID)
	if res.Replayed {
		c.Set(headerIdempotencyReplayed, "true")
	} else if h.metrics != nil {
		h.metrics.JobsCreated.WithLabelValues(res.Job.Type, res.Job.Queue).Inc()
	}

	return c.Status(fiber.StatusAccepted).JSON(dto.JobResponse{
		Data: dto.JobFromDomain(res.Job),
	})
}

// GetJob handles GET /api/v1/jobs/:id.
//
// @Summary Get job details
// @Description Returns a single job owned by the authenticated client. Returns 404 for unknown IDs or jobs belonging to another client.
// @Tags Jobs
// @Produce json
// @Security ApiKeyAuth
// @Param X-Request-ID header string false "Optional 1..128 printable ASCII correlation ID (0x21..0x7E)"
// @Param id path string true "Job ID (UUIDv7)"
// @Success 200 {object} dto.JobResponse
// @Header 200 {string} X-Request-ID "Request correlation ID"
// @Failure 401 {object} dto.ErrorResponse
// @Failure 403 {object} dto.ErrorResponse
// @Failure 404 {object} dto.ErrorResponse
// @Failure 429 {object} dto.ErrorResponse
// @Failure 500 {object} dto.ErrorResponse
// @Failure 503 {object} dto.ErrorResponse
// @Router /api/v1/jobs/{id} [get]
func (h *JobsHandler) GetJob(c fiber.Ctx) error {
	principal, ok := middleware.GetPrincipal(c)
	if !ok {
		return middleware.WriteError(c, fiber.StatusUnauthorized, "INVALID_API_KEY", "invalid or missing API key")
	}

	job, err := h.querier.GetJob(c.Context(), principal, c.Params("id"))
	if err != nil {
		return h.writeDomainError(c, err)
	}
	return c.Status(fiber.StatusOK).JSON(dto.JobResponse{
		Data: dto.JobFromDomain(job),
	})
}

// ListJobs handles GET /api/v1/jobs.
//
// @Summary List client jobs
// @Description Lists jobs owned by the authenticated client with whitelisted queue/status filters and pagination.
// @Tags Jobs
// @Produce json
// @Security ApiKeyAuth
// @Param X-Request-ID header string false "Optional 1..128 printable ASCII correlation ID (0x21..0x7E)"
// @Param queue query string false "Queue name filter (email, webhook)"
// @Param status query string false "Job status filter"
// @Param page query int false "Page number (>= 1)" default(1)
// @Param limit query int false "Page size (1..100)" default(20)
// @Success 200 {object} dto.JobListResponse
// @Header 200 {string} X-Request-ID "Request correlation ID"
// @Failure 400 {object} dto.ErrorResponse
// @Failure 401 {object} dto.ErrorResponse
// @Failure 403 {object} dto.ErrorResponse
// @Failure 422 {object} dto.ErrorResponse
// @Failure 429 {object} dto.ErrorResponse
// @Failure 500 {object} dto.ErrorResponse
// @Failure 503 {object} dto.ErrorResponse
// @Router /api/v1/jobs [get]
func (h *JobsHandler) ListJobs(c fiber.Ctx) error {
	principal, ok := middleware.GetPrincipal(c)
	if !ok {
		return middleware.WriteError(c, fiber.StatusUnauthorized, "INVALID_API_KEY", "invalid or missing API key")
	}

	page, err := parseOptionalQueryInt(c.Query("page"))
	if err != nil {
		return middleware.WriteError(c, fiber.StatusBadRequest, "INVALID_REQUEST", "invalid page query parameter",
			domain.ValidationDetail{Field: "page", Reason: "must be an integer"})
	}
	limit, err := parseOptionalQueryInt(c.Query("limit"))
	if err != nil {
		return middleware.WriteError(c, fiber.StatusBadRequest, "INVALID_REQUEST", "invalid limit query parameter",
			domain.ValidationDetail{Field: "limit", Reason: "must be an integer"})
	}

	res, err := h.querier.ListJobs(c.Context(), principal, jobs.ListJobsQuery{
		Queue:  c.Query("queue"),
		Status: c.Query("status"),
		Page:   page,
		Limit:  limit,
	})
	if err != nil {
		return h.writeDomainError(c, err)
	}

	items := make([]dto.JobData, len(res.Jobs))
	for i := range res.Jobs {
		items[i] = dto.JobFromDomain(res.Jobs[i])
	}
	return c.Status(fiber.StatusOK).JSON(dto.JobListResponse{
		Data: items,
		Meta: dto.PaginationMeta{
			Page:  res.Page,
			Limit: res.Limit,
			Total: res.Total,
		},
	})
}

// GetJobAttempts handles GET /api/v1/jobs/:id/attempts.
//
// @Summary List job execution attempts
// @Description Returns execution attempts for a job owned by the authenticated client as a flat array.
// @Tags Jobs
// @Produce json
// @Security ApiKeyAuth
// @Param X-Request-ID header string false "Optional 1..128 printable ASCII correlation ID (0x21..0x7E)"
// @Param id path string true "Job ID (UUIDv7)"
// @Success 200 {object} dto.AttemptListResponse
// @Header 200 {string} X-Request-ID "Request correlation ID"
// @Failure 401 {object} dto.ErrorResponse
// @Failure 403 {object} dto.ErrorResponse
// @Failure 404 {object} dto.ErrorResponse
// @Failure 429 {object} dto.ErrorResponse
// @Failure 500 {object} dto.ErrorResponse
// @Failure 503 {object} dto.ErrorResponse
// @Router /api/v1/jobs/{id}/attempts [get]
func (h *JobsHandler) GetJobAttempts(c fiber.Ctx) error {
	principal, ok := middleware.GetPrincipal(c)
	if !ok {
		return middleware.WriteError(c, fiber.StatusUnauthorized, "INVALID_API_KEY", "invalid or missing API key")
	}

	attempts, err := h.querier.GetJobAttempts(c.Context(), principal, c.Params("id"))
	if err != nil {
		return h.writeDomainError(c, err)
	}
	items := make([]dto.AttemptData, len(attempts))
	for i := range attempts {
		items[i] = dto.AttemptFromDomain(attempts[i])
	}
	return c.Status(fiber.StatusOK).JSON(dto.AttemptListResponse{
		Data: items,
	})
}

func (h *JobsHandler) writeDomainError(c fiber.Ctx, err error) error {
	var valErr *domain.ValidationError
	var details []domain.ValidationDetail
	if errors.As(err, &valErr) {
		details = valErr.Details
	}

	switch {
	case errors.Is(err, domain.ErrInvalidJSON), errors.Is(err, domain.ErrDuplicateJSONKey), errors.Is(err, domain.ErrInvalidIdempotencyKey):
		h.recordRejection("invalid_request")
		return middleware.WriteError(c, fiber.StatusBadRequest, "INVALID_REQUEST", err.Error(), details...)

	case errors.Is(err, domain.ErrClientDisabled), errors.Is(err, domain.ErrInvalidAPIKey):
		return middleware.WriteError(c, fiber.StatusUnauthorized, "INVALID_API_KEY", "invalid or missing API key")

	case errors.Is(err, domain.ErrJobTypeNotAllowed):
		h.recordRejection("job_type_not_allowed")
		return middleware.WriteError(c, fiber.StatusForbidden, "JOB_TYPE_NOT_ALLOWED", "job type is not allowed for this client")

	case errors.Is(err, domain.ErrJobNotFound):
		return middleware.WriteError(c, fiber.StatusNotFound, "JOB_NOT_FOUND", "job not found")

	case errors.Is(err, domain.ErrIdempotencyConflict):
		h.recordRejection("idempotency_conflict")
		return middleware.WriteError(c, fiber.StatusConflict, "IDEMPOTENCY_CONFLICT", "idempotency key already used with different request payload")

	case errors.Is(err, domain.ErrInvalidTransition):
		h.recordRejection("invalid_state_transition")
		return middleware.WriteError(c, fiber.StatusConflict, "INVALID_STATE_TRANSITION", "invalid job state transition")

	case errors.Is(err, domain.ErrUnsupportedJobType):
		h.recordRejection("unsupported_job_type")
		return middleware.WriteError(c, fiber.StatusUnprocessableEntity, "UNSUPPORTED_JOB_TYPE", "job type is not supported", details...)

	case errors.Is(err, domain.ErrUnsupportedPayloadVersion):
		h.recordRejection("unsupported_payload_version")
		return middleware.WriteError(c, fiber.StatusUnprocessableEntity, "UNSUPPORTED_PAYLOAD_VERSION", "payload version is not supported", details...)

	case errors.Is(err, domain.ErrQueueMismatch), errors.Is(err, domain.ErrInvalidSchedule), errors.Is(err, domain.ErrValidationFailed):
		h.recordRejection("validation_failed")
		return middleware.WriteError(c, fiber.StatusUnprocessableEntity, "VALIDATION_FAILED", err.Error(), details...)

	case errors.Is(err, domain.ErrClientQueueLimitExceeded):
		h.recordRejection("client_queue_limit_exceeded")
		c.Set("Retry-After", "5")
		return middleware.WriteError(c, fiber.StatusTooManyRequests, "CLIENT_QUEUE_LIMIT_EXCEEDED", "client active job limit exceeded")

	case errors.Is(err, domain.ErrSystemBackpressure):
		h.recordRejection("system_backpressure")
		c.Set("Retry-After", "10")
		return middleware.WriteError(c, fiber.StatusServiceUnavailable, "SYSTEM_BACKPRESSURE", "system backpressure active; retry later")

	default:
		return middleware.WriteError(c, fiber.StatusInternalServerError, "INTERNAL_ERROR", "internal server error")
	}
}

func (h *JobsHandler) recordRejection(reason string) {
	if h.metrics != nil {
		h.metrics.APIRejected.WithLabelValues(reason).Inc()
	}
}

func parseOptionalQueryInt(raw string) (int, error) {
	if raw == "" {
		return 0, nil
	}
	return strconv.Atoi(raw)
}
