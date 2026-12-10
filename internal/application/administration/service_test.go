package administration_test

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lathief/Antriaga/internal/application/administration"
	"github.com/lathief/Antriaga/internal/application/ports"
	"github.com/lathief/Antriaga/internal/domain"
	"github.com/lathief/Antriaga/internal/platform/credentials"
	"github.com/lathief/Antriaga/internal/platform/logger"
	"github.com/stretchr/testify/require"
)

type fakeClock struct{ now time.Time }

func (f fakeClock) Now() time.Time { return f.now }

type uuidGen struct{}

func (uuidGen) NewID() (string, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return "", err
	}
	return id.String(), nil
}

type memStore struct {
	clients   map[string]domain.Client
	keys      map[string]domain.APIKey
	failTxErr error
}

func newMemStore() *memStore {
	return &memStore{
		clients: make(map[string]domain.Client),
		keys:    make(map[string]domain.APIKey),
	}
}

func (m *memStore) Create(_ context.Context, c domain.Client) error {
	for _, ex := range m.clients {
		if ex.Code == c.Code {
			return domain.ErrClientCodeConflict
		}
	}
	m.clients[c.ID] = c
	return nil
}

func (m *memStore) FindByCode(_ context.Context, code string) (*domain.Client, error) {
	for _, c := range m.clients {
		if c.Code == code {
			cp := c
			return &cp, nil
		}
	}
	return nil, domain.ErrClientNotFound
}

func (m *memStore) FindByID(_ context.Context, id string) (*domain.Client, error) {
	c, ok := m.clients[id]
	if !ok {
		return nil, domain.ErrClientNotFound
	}
	return &c, nil
}

func (m *memStore) FindByIDForUpdate(ctx context.Context, id string) (*domain.Client, error) {
	return m.FindByID(ctx, id)
}

func (m *memStore) List(_ context.Context) ([]domain.Client, error) {
	out := make([]domain.Client, 0, len(m.clients))
	for _, c := range m.clients {
		out = append(out, c)
	}
	return out, nil
}

func (m *memStore) Disable(_ context.Context, id string, disabledAt time.Time) error {
	c, ok := m.clients[id]
	if !ok {
		return domain.ErrClientNotFound
	}
	c.Status = domain.ClientStatusDisabled
	c.DisabledAt = &disabledAt
	m.clients[id] = c
	return nil
}

type memKeyRepo struct{ *memStore }

func (m *memStore) CreateKey(_ context.Context, k domain.APIKey) error {
	m.keys[k.ID] = k
	return nil
}

type memUOW struct {
	store     *memStore
	failTxErr error
}

func (u *memUOW) WithinTx(ctx context.Context, fn func(context.Context, ports.ClientRepository, ports.APIKeyRepository) error) error {
	if u.failTxErr != nil {
		return u.failTxErr
	}
	return fn(ctx, u.store, &memKeyRepo{u.store})
}

func (k *memKeyRepo) Create(_ context.Context, key domain.APIKey) error {
	k.keys[key.ID] = key
	return nil
}

func (k *memKeyRepo) FindByID(_ context.Context, id string) (*domain.APIKey, error) {
	v, ok := k.keys[id]
	if !ok {
		return nil, domain.ErrAPIKeyNotFound
	}
	return &v, nil
}

func (k *memKeyRepo) FindByIDWithClient(_ context.Context, id string) (*ports.APIKeyWithClient, error) {
	v, ok := k.keys[id]
	if !ok {
		return nil, domain.ErrAPIKeyNotFound
	}
	c, ok := k.clients[v.ClientID]
	if !ok {
		return nil, domain.ErrClientNotFound
	}
	return &ports.APIKeyWithClient{Key: v, Client: c}, nil
}

func (k *memKeyRepo) ListByClientID(_ context.Context, clientID string) ([]domain.APIKey, error) {
	var out []domain.APIKey
	for _, v := range k.keys {
		if v.ClientID == clientID {
			out = append(out, v)
		}
	}
	return out, nil
}

func (k *memKeyRepo) Revoke(_ context.Context, id string, revokedAt time.Time) error {
	v, ok := k.keys[id]
	if !ok {
		return domain.ErrAPIKeyNotFound
	}
	v.Status = domain.APIKeyStatusRevoked
	v.RevokedAt = &revokedAt
	k.keys[id] = v
	return nil
}

func (k *memKeyRepo) UpdateExpiry(_ context.Context, id string, expiresAt time.Time, updatedAt time.Time) error {
	v, ok := k.keys[id]
	if !ok {
		return domain.ErrAPIKeyNotFound
	}
	v.ExpiresAt = &expiresAt
	v.UpdatedAt = updatedAt
	k.keys[id] = v
	return nil
}

func TestAdministration_LifecycleAndNoSecretLeakOnCommitFailure(t *testing.T) {
	store := newMemStore()
	uow := &memUOW{store: store}
	keyRepo := &memKeyRepo{store}
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

	var logBuf bytes.Buffer
	log := logger.New(logger.Options{
		Service:     "antriaga",
		Component:   "admin",
		Environment: "test",
		Version:     "dev",
		InstanceID:  "adm-1",
		Level:       "info",
		Output:      &logBuf,
	})

	pepper := bytes.Repeat([]byte{0x42}, 32)
	svc, err := administration.NewService(
		uow, store, keyRepo, credentials.Service{}, uuidGen{}, fakeClock{now: now},
		domain.NewCoreMVPRegistry(), log,
		administration.Config{Pepper: pepper, Environment: "test", DefaultExpiry: 90 * 24 * time.Hour},
	)
	require.NoError(t, err)

	ctx := context.Background()
	client, err := svc.CreateClient(ctx, administration.CreateClientInput{
		Code:            "billing",
		Name:            "Billing Service",
		AllowedJobTypes: []string{domain.JobTypeEmailSend},
	})
	require.NoError(t, err)
	require.Equal(t, "billing", client.Code)

	issued, err := svc.IssueAPIKey(ctx, administration.IssueAPIKeyInput{
		ClientCode: "billing",
		Label:      "primary",
		Scopes:     []string{domain.ScopeJobsCreate, domain.ScopeJobsRead},
	})
	require.NoError(t, err)
	require.NotEmpty(t, issued.Plaintext)
	require.NotContains(t, logBuf.String(), issued.Plaintext, "plaintext key must never be logged")

	// ListAPIKeys strips SecretDigest
	listed, err := svc.ListAPIKeys(ctx, "billing")
	require.NoError(t, err)
	require.Len(t, listed, 1)
	require.Nil(t, listed[0].SecretDigest)

	// Rotate with 24h overlap
	rotated, err := svc.RotateAPIKey(ctx, issued.Key.ID, 24*time.Hour)
	require.NoError(t, err)
	require.NotEqual(t, issued.Key.ID, rotated.Key.ID)
	require.NotContains(t, logBuf.String(), rotated.Plaintext)

	oldKey := store.keys[issued.Key.ID]
	require.NotNil(t, oldKey.ExpiresAt)
	require.Equal(t, now.Add(24*time.Hour), *oldKey.ExpiresAt)

	// Failed DB commit must NOT return plaintext or emit created log
	uow.failTxErr = errors.New("db commit failed")
	failed, err := svc.IssueAPIKey(ctx, administration.IssueAPIKeyInput{
		ClientCode: "billing",
		Label:      "fail-key",
		Scopes:     []string{domain.ScopeJobsRead},
	})
	require.Error(t, err)
	require.Empty(t, failed.Plaintext)
	uow.failTxErr = nil

	// Revoke & disable
	require.NoError(t, svc.RevokeAPIKey(ctx, rotated.Key.ID, "compromised"))
	require.Equal(t, domain.APIKeyStatusRevoked, store.keys[rotated.Key.ID].Status)

	require.NoError(t, svc.DisableClient(ctx, "billing", "retired"))
	require.Equal(t, domain.ClientStatusDisabled, store.clients[client.ID].Status)
}
