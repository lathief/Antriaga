package jobs_test

import (
	"context"
	"testing"
	"time"

	"github.com/lathief/Antriaga/internal/application/jobs"
	"github.com/lathief/Antriaga/internal/application/ports"
	"github.com/lathief/Antriaga/internal/domain"
	"github.com/stretchr/testify/require"
)

type stubQueryRepo struct {
	jobs     map[string]domain.Job
	attempts map[string][]domain.Attempt
}

func (r *stubQueryRepo) FindByID(_ context.Context, clientID, jobID string) (*domain.Job, error) {
	j, ok := r.jobs[jobID]
	if !ok || j.ClientID != clientID {
		return nil, domain.ErrJobNotFound
	}
	cp := j
	return &cp, nil
}
func (r *stubQueryRepo) FindByIdempotencyKey(context.Context, string, string) (*domain.Job, error) {
	return nil, domain.ErrJobNotFound
}
func (r *stubQueryRepo) List(_ context.Context, clientID string, f ports.JobFilter) ([]domain.Job, int64, error) {
	var out []domain.Job
	for _, j := range r.jobs {
		if j.ClientID != clientID {
			continue
		}
		if f.Queue != "" && j.Queue != f.Queue {
			continue
		}
		if f.Status != "" && j.Status != f.Status {
			continue
		}
		out = append(out, j)
	}
	return out, int64(len(out)), nil
}
func (r *stubQueryRepo) CountActiveByClient(context.Context, string, int) (int, error) { return 0, nil }
func (r *stubQueryRepo) CountActiveGlobalBounded(context.Context, int) (int, error)    { return 0, nil }
func (r *stubQueryRepo) Insert(context.Context, domain.Job) error                      { return nil }
func (r *stubQueryRepo) ListByJobID(_ context.Context, jobID string) ([]domain.Attempt, error) {
	return append([]domain.Attempt(nil), r.attempts[jobID]...), nil
}

func TestQueryService_ClientIsolationRedactionAndFilterValidation(t *testing.T) {
	leaseTok := "secret-lease-token"
	reqHash := "abc123"
	leakedErr := "upstream failed with ant_live_abc_secret"
	safeErr := "upstream returned 503"
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

	repo := &stubQueryRepo{
		jobs: map[string]domain.Job{
			"job-a": {
				ID: "job-a", ClientID: "client-a", Queue: "email", Type: "email.send",
				Payload: `{"to":"pii@example.com"}`, Status: domain.JobStatusQueued,
				LeaseToken: &leaseTok, RequestHash: &reqHash, LastErrorMessage: &leakedErr, CreatedAt: now,
			},
			"job-b": {
				ID: "job-b", ClientID: "client-b", Queue: "webhook", Type: "webhook.deliver",
				Payload: `{"event":"secret"}`, Status: domain.JobStatusQueued, CreatedAt: now,
			},
		},
		attempts: map[string][]domain.Attempt{
			"job-a": {
				{ID: 1, JobID: "job-a", AttemptNumber: 1, LeaseToken: leaseTok, Status: domain.AttemptStatusRetryableFailed, ErrorMessage: &safeErr, StartedAt: now},
			},
			"job-b": {
				{ID: 2, JobID: "job-b", AttemptNumber: 1, LeaseToken: leaseTok, Status: domain.AttemptStatusCompleted, StartedAt: now},
			},
		},
	}

	svc := jobs.NewQueryService(repo, repo, domain.NewCoreMVPRegistry())
	principalA := domain.AuthPrincipal{ClientID: "client-a", APIKeyID: "k-a", Scopes: []string{domain.ScopeJobsRead}}

	// Owner read strips payload, lease_token, request_hash, and redacts secret-like error
	got, err := svc.GetJob(context.Background(), principalA, "job-a")
	require.NoError(t, err)
	require.Empty(t, got.Payload)
	require.Nil(t, got.LeaseToken)
	require.Nil(t, got.RequestHash)
	require.NotNil(t, got.LastErrorMessage)
	require.Equal(t, "[REDACTED]", *got.LastErrorMessage)

	// Cross-client read returns ErrJobNotFound (404)
	_, err = svc.GetJob(context.Background(), principalA, "job-b")
	require.ErrorIs(t, err, domain.ErrJobNotFound)

	// Cross-client attempts returns ErrJobNotFound (404)
	_, err = svc.GetJobAttempts(context.Background(), principalA, "job-b")
	require.ErrorIs(t, err, domain.ErrJobNotFound)

	// Owner attempts strips lease_token and preserves safe error
	attempts, err := svc.GetJobAttempts(context.Background(), principalA, "job-a")
	require.NoError(t, err)
	require.Len(t, attempts, 1)
	require.Empty(t, attempts[0].LeaseToken)
	require.NotNil(t, attempts[0].ErrorMessage)
	require.Equal(t, safeErr, *attempts[0].ErrorMessage)

	// List returns only client A
	listRes, err := svc.ListJobs(context.Background(), principalA, jobs.ListJobsQuery{Page: 1, Limit: 20})
	require.NoError(t, err)
	require.Equal(t, int64(1), listRes.Total)
	require.Len(t, listRes.Jobs, 1)
	require.Equal(t, "job-a", listRes.Jobs[0].ID)

	// Invalid filters rejected
	_, err = svc.ListJobs(context.Background(), principalA, jobs.ListJobsQuery{Queue: "unknown", Status: "bogus", Page: -1, Limit: 500})
	require.ErrorIs(t, err, domain.ErrValidationFailed)
}
