package authentication_test

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lathief/Antriaga/internal/application/authentication"
	"github.com/lathief/Antriaga/internal/application/ports"
	"github.com/lathief/Antriaga/internal/domain"
	"github.com/lathief/Antriaga/internal/platform/credentials"
	"github.com/lathief/Antriaga/internal/platform/logger"
	"github.com/stretchr/testify/require"
)

type fixedClock struct{ now time.Time }

func (f fixedClock) Now() time.Time { return f.now }

type fakeKeyRepo struct {
	rows    map[string]ports.APIKeyWithClient
	failErr error
}

func (f *fakeKeyRepo) Create(context.Context, domain.APIKey) error { return nil }
func (f *fakeKeyRepo) FindByID(context.Context, string) (*domain.APIKey, error) {
	return nil, domain.ErrAPIKeyNotFound
}
func (f *fakeKeyRepo) FindByIDWithClient(_ context.Context, id string) (*ports.APIKeyWithClient, error) {
	if f.failErr != nil {
		return nil, f.failErr
	}
	v, ok := f.rows[id]
	if !ok {
		return nil, domain.ErrAPIKeyNotFound
	}
	return &v, nil
}
func (f *fakeKeyRepo) ListByClientID(context.Context, string) ([]domain.APIKey, error) {
	return nil, nil
}
func (f *fakeKeyRepo) Revoke(context.Context, string, time.Time) error { return nil }
func (f *fakeKeyRepo) UpdateExpiry(context.Context, string, time.Time, time.Time) error {
	return nil
}

func TestAuthenticate_MatrixAndNoSecretLeaks(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	pepper := bytes.Repeat([]byte{0x91}, 32)
	keyID := uuid.Must(uuid.NewV7()).String()
	clientID := uuid.Must(uuid.NewV7()).String()

	validPlain, digest, err := credentials.Generate(keyID, "test", pepper)
	require.NoError(t, err)

	expFuture := now.Add(time.Hour)
	expPast := now.Add(-time.Second)
	revokedAt := now.Add(-time.Minute)

	repo := &fakeKeyRepo{rows: map[string]ports.APIKeyWithClient{}}
	var logBuf bytes.Buffer
	log := logger.New(logger.Options{
		Service:     "antriaga",
		Component:   "api",
		Environment: "test",
		Version:     "dev",
		InstanceID:  "auth-1",
		Level:       "debug",
		Output:      &logBuf,
	})

	svc, err := authentication.NewService(repo, credentials.Service{}, fixedClock{now: now}, log, authentication.Config{
		Pepper:              pepper,
		ExpectedEnvironment: "test",
		MaxKeyLength:        256,
	})
	require.NoError(t, err)

	// 1. Valid active key & client
	repo.rows[keyID] = ports.APIKeyWithClient{
		Key: domain.APIKey{
			ID:           keyID,
			ClientID:     clientID,
			Environment:  "test",
			SecretDigest: digest[:],
			Scopes:       []string{domain.ScopeJobsCreate, domain.ScopeJobsRead},
			Status:       domain.APIKeyStatusActive,
			ExpiresAt:    &expFuture,
		},
		Client: domain.Client{ID: clientID, Code: "svc-a", Status: domain.ClientStatusActive},
	}

	p, err := svc.Authenticate(context.Background(), validPlain)
	require.NoError(t, err)
	require.Equal(t, clientID, p.ClientID)
	require.Equal(t, keyID, p.APIKeyID)
	require.True(t, p.HasScope(domain.ScopeJobsCreate))

	// 2. Typo / wrong secret
	_, err = svc.Authenticate(context.Background(), validPlain+"x")
	require.ErrorIs(t, err, domain.ErrInvalidAPIKey)

	// 3. Unknown key ID
	unknownPlain, _, _ := credentials.Generate(uuid.Must(uuid.NewV7()).String(), "test", pepper)
	_, err = svc.Authenticate(context.Background(), unknownPlain)
	require.ErrorIs(t, err, domain.ErrInvalidAPIKey)

	// 4. Environment mismatch (live key on test server)
	livePlain, _, _ := credentials.Generate(uuid.Must(uuid.NewV7()).String(), "live", pepper)
	_, err = svc.Authenticate(context.Background(), livePlain)
	require.ErrorIs(t, err, domain.ErrInvalidAPIKey)

	// 5. Expired key
	row := repo.rows[keyID]
	row.Key.ExpiresAt = &expPast
	repo.rows[keyID] = row
	_, err = svc.Authenticate(context.Background(), validPlain)
	require.ErrorIs(t, err, domain.ErrInvalidAPIKey)

	// 6. Revoked key
	row.Key.ExpiresAt = &expFuture
	row.Key.Status = domain.APIKeyStatusRevoked
	row.Key.RevokedAt = &revokedAt
	repo.rows[keyID] = row
	_, err = svc.Authenticate(context.Background(), validPlain)
	require.ErrorIs(t, err, domain.ErrInvalidAPIKey)

	// 7. Disabled client
	row.Key.Status = domain.APIKeyStatusActive
	row.Key.RevokedAt = nil
	row.Client.Status = domain.ClientStatusDisabled
	repo.rows[keyID] = row
	_, err = svc.Authenticate(context.Background(), validPlain)
	require.ErrorIs(t, err, domain.ErrInvalidAPIKey)

	// 8. MySQL outage -> fail closed ErrAuthBackendUnavailable (503)
	repo.failErr = errors.New("mysql connection refused")
	_, err = svc.Authenticate(context.Background(), validPlain)
	require.ErrorIs(t, err, authentication.ErrAuthBackendUnavailable)

	// Ensure no raw secrets ever appeared in logs
	require.NotContains(t, logBuf.String(), validPlain)
	require.NotContains(t, logBuf.String(), unknownPlain)
	require.NotContains(t, logBuf.String(), livePlain)
}
