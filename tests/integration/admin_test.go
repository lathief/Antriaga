//go:build integration

package integration

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/lathief/Antriaga/internal/adapters/outbound/mysql"
	"github.com/lathief/Antriaga/internal/adapters/outbound/system"
	"github.com/lathief/Antriaga/internal/application/administration"
	"github.com/lathief/Antriaga/internal/domain"
	"github.com/lathief/Antriaga/internal/platform/credentials"
	"github.com/lathief/Antriaga/internal/platform/logger"
	"github.com/stretchr/testify/require"
)

func TestAdminService_MySQLIntegration(t *testing.T) {
	env := newIsolatedMySQL(t)
	runMigrationsUp(t, env.DB)

	var logBuf bytes.Buffer
	log := logger.New(logger.Options{
		Service:     "antriaga",
		Component:   "admin",
		Environment: "test",
		Version:     "dev",
		InstanceID:  "adm-it",
		Level:       "info",
		Output:      &logBuf,
	})

	pepper := bytes.Repeat([]byte{0x77}, 32)
	clientRepo := mysql.NewClientRepository(env.DB)
	keyRepo := mysql.NewAPIKeyRepository(env.DB)
	svc, err := administration.NewService(
		mysql.NewAdminUnitOfWork(env.DB),
		clientRepo,
		keyRepo,
		credentials.Service{},
		system.UUIDv7Generator{},
		system.RealClock{},
		domain.NewCoreMVPRegistry(),
		log,
		administration.Config{
			Pepper:        pepper,
			PepperVersion: 1,
			Environment:   "test",
			DefaultExpiry: 90 * 24 * time.Hour,
		},
	)
	require.NoError(t, err)

	ctx := context.Background()

	// Create 3 clients testing allowed_job_types semantics: nil (NULL), [] (deny all), allowlist.
	cAll, err := svc.CreateClient(ctx, administration.CreateClientInput{Code: "all-svc", Name: "All Service", AllowedJobTypes: nil})
	require.NoError(t, err)
	cNone, err := svc.CreateClient(ctx, administration.CreateClientInput{Code: "none-svc", Name: "None Service", AllowedJobTypes: []string{}})
	require.NoError(t, err)
	cEmail, err := svc.CreateClient(ctx, administration.CreateClientInput{Code: "email-svc", Name: "Email Service", AllowedJobTypes: []string{domain.JobTypeEmailSend}})
	require.NoError(t, err)

	// Duplicate code rejected
	_, err = svc.CreateClient(ctx, administration.CreateClientInput{Code: "all-svc", Name: "Dup"})
	require.ErrorIs(t, err, domain.ErrClientCodeConflict)

	// Verify round-trip NULL vs [] vs allowlist
	loadedAll, err := clientRepo.FindByID(ctx, cAll.ID)
	require.NoError(t, err)
	require.Nil(t, loadedAll.AllowedJobTypes)
	require.True(t, loadedAll.AllowsJobType(domain.JobTypeWebhookDeliver))

	loadedNone, err := clientRepo.FindByID(ctx, cNone.ID)
	require.NoError(t, err)
	require.NotNil(t, loadedNone.AllowedJobTypes)
	require.Empty(t, loadedNone.AllowedJobTypes)
	require.False(t, loadedNone.AllowsJobType(domain.JobTypeEmailSend))

	loadedEmail, err := clientRepo.FindByID(ctx, cEmail.ID)
	require.NoError(t, err)
	require.True(t, loadedEmail.AllowsJobType(domain.JobTypeEmailSend))
	require.False(t, loadedEmail.AllowsJobType(domain.JobTypeWebhookDeliver))

	// Issue key, verify digest in DB, never plaintext
	issued, err := svc.IssueAPIKey(ctx, administration.IssueAPIKeyInput{
		ClientCode: "email-svc",
		Label:      "primary",
		Scopes:     []string{domain.ScopeJobsCreate, domain.ScopeJobsRead},
	})
	require.NoError(t, err)
	require.NotEmpty(t, issued.Plaintext)
	require.NotContains(t, logBuf.String(), issued.Plaintext)

	joined, err := keyRepo.FindByIDWithClient(ctx, issued.Key.ID)
	require.NoError(t, err)
	require.True(t, credentials.Verify(issued.Plaintext, joined.Key.SecretDigest, pepper))
	require.Equal(t, cEmail.ID, joined.Client.ID)

	// Rotate & revoke
	rotated, err := svc.RotateAPIKey(ctx, issued.Key.ID, time.Hour)
	require.NoError(t, err)
	require.NotEqual(t, issued.Key.ID, rotated.Key.ID)
	require.NoError(t, svc.RevokeAPIKey(ctx, rotated.Key.ID, "test-revoke"))

	revokedRow, err := keyRepo.FindByID(ctx, rotated.Key.ID)
	require.NoError(t, err)
	require.Equal(t, domain.APIKeyStatusRevoked, revokedRow.Status)
	require.NotNil(t, revokedRow.RevokedAt)

	// Disable client
	require.NoError(t, svc.DisableClient(ctx, "email-svc", "retired"))
	disabledClient, err := clientRepo.FindByID(ctx, cEmail.ID)
	require.NoError(t, err)
	require.Equal(t, domain.ClientStatusDisabled, disabledClient.Status)
}
