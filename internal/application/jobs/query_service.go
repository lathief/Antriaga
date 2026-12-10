package jobs

import (
	"context"
	"strings"

	"github.com/lathief/Antriaga/internal/application/ports"
	"github.com/lathief/Antriaga/internal/domain"
)

const (
	defaultListPage  = 1
	defaultListLimit = 20
	maxListLimit     = 100
	maxErrorMsgBytes = 512
)

// QueryService implements strictly client-scoped read operations for jobs and attempts (§12.1, §27.4).
type QueryService struct {
	jobs     ports.JobRepository
	attempts ports.AttemptRepository
	registry *domain.Registry
}

// NewQueryService creates a QueryService.
func NewQueryService(jobRepo ports.JobRepository, attemptRepo ports.AttemptRepository, registry *domain.Registry) *QueryService {
	return &QueryService{
		jobs:     jobRepo,
		attempts: attemptRepo,
		registry: registry,
	}
}

// GetJob returns a single job owned by principal.ClientID with internal/sensitive fields stripped.
// Unknown IDs and jobs belonging to other clients both return domain.ErrJobNotFound (404).
func (s *QueryService) GetJob(ctx context.Context, principal domain.AuthPrincipal, jobID string) (domain.Job, error) {
	id := strings.TrimSpace(jobID)
	if id == "" {
		return domain.Job{}, domain.ErrJobNotFound
	}
	job, err := s.jobs.FindByID(ctx, principal.ClientID, id)
	if err != nil {
		return domain.Job{}, err
	}
	return redactJobForRead(*job), nil
}

// ListJobsQuery defines whitelisted query filters and pagination bounds.
type ListJobsQuery struct {
	Queue  string
	Status string
	Page   int
	Limit  int
}

// ListJobsResult holds paginated redacted jobs and total count for the authenticated client.
type ListJobsResult struct {
	Jobs  []domain.Job
	Page  int
	Limit int
	Total int64
}

// ListJobs validates filters/pagination and returns only jobs owned by principal.ClientID.
func (s *QueryService) ListJobs(ctx context.Context, principal domain.AuthPrincipal, q ListJobsQuery) (ListJobsResult, error) {
	page := q.Page
	if page == 0 {
		page = defaultListPage
	}
	limit := q.Limit
	if limit == 0 {
		limit = defaultListLimit
	}

	var details []domain.ValidationDetail
	if page < 1 {
		details = append(details, domain.ValidationDetail{Field: "page", Reason: "must be >= 1"})
	}
	if limit < 1 || limit > maxListLimit {
		details = append(details, domain.ValidationDetail{Field: "limit", Reason: "must be between 1 and 100"})
	}

	queue := strings.TrimSpace(q.Queue)
	if queue != "" && !s.registry.IsKnownQueue(queue) {
		details = append(details, domain.ValidationDetail{Field: "queue", Reason: "unknown queue filter"})
	}

	statusStr := strings.TrimSpace(q.Status)
	var status domain.JobStatus
	if statusStr != "" {
		status = domain.JobStatus(statusStr)
		if !status.IsValid() {
			details = append(details, domain.ValidationDetail{Field: "status", Reason: "unknown status filter"})
		}
	}

	if len(details) > 0 {
		return ListJobsResult{}, &domain.ValidationError{
			Sentinel: domain.ErrValidationFailed,
			Message:  "invalid query parameters",
			Details:  details,
		}
	}

	items, total, err := s.jobs.List(ctx, principal.ClientID, ports.JobFilter{
		Queue:  queue,
		Status: status,
		Page:   page,
		Limit:  limit,
	})
	if err != nil {
		return ListJobsResult{}, err
	}

	redacted := make([]domain.Job, len(items))
	for i := range items {
		redacted[i] = redactJobForRead(items[i])
	}
	return ListJobsResult{
		Jobs:  redacted,
		Page:  page,
		Limit: limit,
		Total: total,
	}, nil
}

// GetJobAttempts returns sanitized execution attempts for a job owned by principal.ClientID.
// Returns domain.ErrJobNotFound (404) if the job does not exist or belongs to another client.
func (s *QueryService) GetJobAttempts(ctx context.Context, principal domain.AuthPrincipal, jobID string) ([]domain.Attempt, error) {
	id := strings.TrimSpace(jobID)
	if id == "" {
		return nil, domain.ErrJobNotFound
	}
	if _, err := s.jobs.FindByID(ctx, principal.ClientID, id); err != nil {
		return nil, err
	}

	attempts, err := s.attempts.ListByJobID(ctx, id)
	if err != nil {
		return nil, err
	}
	for i := range attempts {
		attempts[i].LeaseToken = ""
		attempts[i].ErrorMessage = sanitizeErrorMessage(attempts[i].ErrorMessage)
	}
	return attempts, nil
}

func redactJobForRead(j domain.Job) domain.Job {
	// Hide internal/sensitive fields per §12.3 and decisions.md.
	j.Payload = ""
	j.LeaseToken = nil
	j.LeaseOwner = nil
	j.RequestHash = nil
	j.LastErrorMessage = sanitizeErrorMessage(j.LastErrorMessage)
	return j
}

func sanitizeErrorMessage(msg *string) *string {
	if msg == nil {
		return nil
	}
	s := strings.TrimSpace(*msg)
	if s == "" {
		return nil
	}
	lower := strings.ToLower(s)
	for _, secret := range []string{"ant_live_", "ant_test_", "bearer ", "password=", "mysql://", "secret="} {
		if strings.Contains(lower, secret) {
			redacted := "[REDACTED]"
			return &redacted
		}
	}
	if len(s) > maxErrorMsgBytes {
		s = s[:maxErrorMsgBytes]
	}
	return &s
}
