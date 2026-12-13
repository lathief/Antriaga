package domain_test

import (
	"errors"
	"testing"
	"time"

	"github.com/lathief/Antriaga/internal/domain"
	"github.com/stretchr/testify/require"
)

func TestJobStatus_TransitionsAndProperties(t *testing.T) {
	validTransitions := [][2]domain.JobStatus{
		{domain.JobStatusScheduled, domain.JobStatusQueued},
		{domain.JobStatusScheduled, domain.JobStatusCancelled},
		{domain.JobStatusQueued, domain.JobStatusProcessing},
		{domain.JobStatusQueued, domain.JobStatusDead},
		{domain.JobStatusQueued, domain.JobStatusCancelled},
		{domain.JobStatusProcessing, domain.JobStatusCompleted},
		{domain.JobStatusProcessing, domain.JobStatusRetrying},
		{domain.JobStatusProcessing, domain.JobStatusDead},
		{domain.JobStatusProcessing, domain.JobStatusQueued},
		{domain.JobStatusRetrying, domain.JobStatusQueued},
		{domain.JobStatusRetrying, domain.JobStatusCancelled},
	}
	for _, tr := range validTransitions {
		require.True(t, tr[0].CanTransitionTo(tr[1]), "%s -> %s should be valid", tr[0], tr[1])
	}

	invalidTransitions := [][2]domain.JobStatus{
		{domain.JobStatusCompleted, domain.JobStatusQueued},
		{domain.JobStatusDead, domain.JobStatusQueued},
		{domain.JobStatusCancelled, domain.JobStatusQueued},
		{domain.JobStatusScheduled, domain.JobStatusProcessing},
		{domain.JobStatusQueued, domain.JobStatusCompleted},
		{domain.JobStatusRetrying, domain.JobStatusProcessing},
	}
	for _, tr := range invalidTransitions {
		require.False(t, tr[0].CanTransitionTo(tr[1]), "%s -> %s should be invalid", tr[0], tr[1])
	}

	require.True(t, domain.JobStatusCompleted.IsTerminal())
	require.True(t, domain.JobStatusDead.IsTerminal())
	require.True(t, domain.JobStatusCancelled.IsTerminal())
	require.False(t, domain.JobStatusQueued.IsTerminal())

	require.True(t, domain.JobStatusScheduled.IsActive())
	require.True(t, domain.JobStatusQueued.IsActive())
	require.True(t, domain.JobStatusProcessing.IsActive())
	require.True(t, domain.JobStatusRetrying.IsActive())
	require.False(t, domain.JobStatusCompleted.IsActive())
	require.False(t, domain.JobStatusDead.IsActive())
}

func TestJob_CanClaim(t *testing.T) {
	job := domain.Job{Status: domain.JobStatusQueued, EnqueueSeq: 2, Attempts: 1, MaxAttempts: 5}
	require.True(t, job.CanClaim(2))
	require.False(t, job.CanClaim(1))

	job.Attempts = 5
	require.False(t, job.CanClaim(2))

	job.Attempts = 0
	job.Status = domain.JobStatusProcessing
	require.False(t, job.CanClaim(2))
}

func TestClient_AllowsJobType(t *testing.T) {
	// nil (SQL NULL) -> allow all
	cAll := domain.Client{Status: domain.ClientStatusActive, AllowedJobTypes: nil}
	require.True(t, cAll.AllowsJobType(domain.JobTypeEmailSend))
	require.True(t, cAll.AllowsJobType(domain.JobTypeWebhookDeliver))

	// empty non-nil (SQL []) -> allow none
	cNone := domain.Client{Status: domain.ClientStatusActive, AllowedJobTypes: []string{}}
	require.False(t, cNone.AllowsJobType(domain.JobTypeEmailSend))

	// explicit allowlist
	cEmailOnly := domain.Client{Status: domain.ClientStatusActive, AllowedJobTypes: []string{domain.JobTypeEmailSend}}
	require.True(t, cEmailOnly.AllowsJobType(domain.JobTypeEmailSend))
	require.False(t, cEmailOnly.AllowsJobType(domain.JobTypeWebhookDeliver))
}

func TestAPIKey_IsUsableAt(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	future := now.Add(time.Hour)
	past := now.Add(-time.Second)

	key := domain.APIKey{Status: domain.APIKeyStatusActive, ExpiresAt: &future}
	require.True(t, key.IsUsableAt(now))

	// Exact expiry timestamp is expired (!now.Before(exp))
	key.ExpiresAt = &now
	require.False(t, key.IsUsableAt(now))

	key.ExpiresAt = &past
	require.False(t, key.IsUsableAt(now))

	key.ExpiresAt = &future
	revoked := now.Add(-time.Minute)
	key.RevokedAt = &revoked
	require.False(t, key.IsUsableAt(now))
}

func TestRegistry_CoreMVP(t *testing.T) {
	reg := domain.NewCoreMVPRegistry()

	spec, err := reg.Lookup(domain.JobTypeEmailSend, 1)
	require.NoError(t, err)
	require.Equal(t, domain.QueueEmail, spec.Queue)

	spec, err = reg.Lookup(domain.JobTypeWebhookDeliver, 1)
	require.NoError(t, err)
	require.Equal(t, domain.QueueWebhook, spec.Queue)

	// Unimplemented blueprint types return ErrUnsupportedJobType
	_, err = reg.Lookup("payment.capture", 1)
	require.ErrorIs(t, err, domain.ErrUnsupportedJobType)
	_, err = reg.Lookup("report.generate", 1)
	require.ErrorIs(t, err, domain.ErrUnsupportedJobType)

	// Known type with unsupported version returns ErrUnsupportedPayloadVersion
	_, err = reg.Lookup(domain.JobTypeEmailSend, 2)
	require.ErrorIs(t, err, domain.ErrUnsupportedPayloadVersion)

	// Mismatched queue rejected
	_, err = reg.ResolveQueue(domain.JobTypeEmailSend, domain.QueueWebhook)
	require.ErrorIs(t, err, domain.ErrQueueMismatch)

	// ExecutionError contract
	cause := errors.New("upstream 429")
	execErr := &domain.ExecutionError{
		Code:       "RATE_LIMITED",
		Retryable:  true,
		RetryAfter: 10 * time.Second,
		SafeReason: "provider throttled request",
		Cause:      cause,
	}
	require.ErrorIs(t, execErr, cause)
	require.Contains(t, execErr.Error(), "RATE_LIMITED")
}
