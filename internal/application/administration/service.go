package administration

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/lathief/Antriaga/internal/application/ports"
	"github.com/lathief/Antriaga/internal/domain"
	"github.com/lathief/Antriaga/internal/platform/logger"
)

// Service implements operator-only client and API key lifecycle management (§27.3).
type Service struct {
	uow        ports.AdminUnitOfWork
	clients    ports.ClientRepository
	keys       ports.APIKeyRepository
	hasher     ports.KeyHasher
	ids        ports.IDGenerator
	clock      ports.Clock
	registry   *domain.Registry
	log        *slog.Logger
	pepper     []byte
	pepperVer  uint16
	env        string
	defaultExp time.Duration
}

// Config configures the administration Service.
type Config struct {
	Pepper        []byte
	PepperVersion uint16
	Environment   string
	DefaultExpiry time.Duration
}

// NewService creates an administration Service.
func NewService(
	uow ports.AdminUnitOfWork,
	clients ports.ClientRepository,
	keys ports.APIKeyRepository,
	hasher ports.KeyHasher,
	ids ports.IDGenerator,
	clock ports.Clock,
	registry *domain.Registry,
	log *slog.Logger,
	cfg Config,
) (*Service, error) {
	if len(cfg.Pepper) < 32 {
		return nil, errors.New("administration: pepper must be at least 32 bytes")
	}
	if cfg.Environment != "test" && cfg.Environment != "live" {
		return nil, errors.New("administration: environment must be test or live")
	}
	if cfg.PepperVersion == 0 {
		cfg.PepperVersion = 1
	}
	if cfg.DefaultExpiry <= 0 {
		cfg.DefaultExpiry = 90 * 24 * time.Hour
	}
	if log == nil {
		log = slog.Default()
	}
	return &Service{
		uow:        uow,
		clients:    clients,
		keys:       keys,
		hasher:     hasher,
		ids:        ids,
		clock:      clock,
		registry:   registry,
		log:        log,
		pepper:     append([]byte(nil), cfg.Pepper...),
		pepperVer:  cfg.PepperVersion,
		env:        cfg.Environment,
		defaultExp: cfg.DefaultExpiry,
	}, nil
}

// CreateClientInput defines inputs for creating a client.
type CreateClientInput struct {
	Code            string
	Name            string
	AllowedJobTypes []string // nil = allow all registered types; empty non-nil = allow none
}

// CreateClient registers a new unique client.
func (s *Service) CreateClient(ctx context.Context, in CreateClientInput) (domain.Client, error) {
	code := strings.TrimSpace(in.Code)
	name := strings.TrimSpace(in.Name)
	if code == "" || len(code) > 80 {
		return domain.Client{}, fmt.Errorf("%w: client code must be 1..80 characters", domain.ErrValidationFailed)
	}
	if name == "" || len(name) > 160 {
		return domain.Client{}, fmt.Errorf("%w: client name must be 1..160 characters", domain.ErrValidationFailed)
	}
	for _, jt := range in.AllowedJobTypes {
		if _, err := s.registry.Lookup(jt, domain.DefaultPayloadVer); err != nil {
			return domain.Client{}, fmt.Errorf("%w: unknown allowed job type %q", domain.ErrUnsupportedJobType, jt)
		}
	}

	id, err := s.ids.NewID()
	if err != nil {
		return domain.Client{}, err
	}
	now := s.clock.Now().UTC().Truncate(time.Millisecond)
	client := domain.Client{
		ID:              id,
		Code:            code,
		Name:            name,
		Status:          domain.ClientStatusActive,
		AllowedJobTypes: in.AllowedJobTypes,
		CreatedAt:       now,
		UpdatedAt:       now,
	}

	if err := s.uow.WithinTx(ctx, func(txCtx context.Context, clients ports.ClientRepository, _ ports.APIKeyRepository) error {
		return clients.Create(txCtx, client)
	}); err != nil {
		return domain.Client{}, err
	}

	s.log.Info("client created",
		slog.String("event", logger.EventClientCreated),
		slog.String("client_id", client.ID),
		slog.String("client_code", client.Code),
	)
	return client, nil
}

// ListClients returns all clients.
func (s *Service) ListClients(ctx context.Context) ([]domain.Client, error) {
	return s.clients.List(ctx)
}

// DisableClient disables a client so all its keys are rejected for new requests.
func (s *Service) DisableClient(ctx context.Context, code, reason string) error {
	var clientID string
	now := s.clock.Now().UTC().Truncate(time.Millisecond)
	if err := s.uow.WithinTx(ctx, func(txCtx context.Context, clients ports.ClientRepository, _ ports.APIKeyRepository) error {
		c, err := clients.FindByCode(txCtx, strings.TrimSpace(code))
		if err != nil {
			return err
		}
		clientID = c.ID
		return clients.Disable(txCtx, c.ID, now)
	}); err != nil {
		return err
	}

	s.log.Info("client disabled",
		slog.String("event", logger.EventClientDisabled),
		slog.String("client_id", clientID),
		slog.String("reason", strings.TrimSpace(reason)),
	)
	return nil
}

// IssueAPIKeyInput defines inputs for issuing a new API key.
type IssueAPIKeyInput struct {
	ClientCode string
	Label      string
	Scopes     []string
	ExpiresIn  time.Duration // <= 0 uses service default
}

// IssuedAPIKey contains the persisted key metadata and the once-only plaintext key.
type IssuedAPIKey struct {
	Key       domain.APIKey
	Plaintext string
}

// IssueAPIKey generates and stores a hashed API key, returning the plaintext only after commit succeeds.
func (s *Service) IssueAPIKey(ctx context.Context, in IssueAPIKeyInput) (IssuedAPIKey, error) {
	label := strings.TrimSpace(in.Label)
	if label == "" || len(label) > 100 {
		return IssuedAPIKey{}, fmt.Errorf("%w: label must be 1..100 characters", domain.ErrValidationFailed)
	}
	scopes, err := validateScopes(in.Scopes)
	if err != nil {
		return IssuedAPIKey{}, err
	}
	expDur := in.ExpiresIn
	if expDur <= 0 {
		expDur = s.defaultExp
	}

	keyID, err := s.ids.NewID()
	if err != nil {
		return IssuedAPIKey{}, err
	}
	plaintext, digest, err := s.hasher.Generate(keyID, s.env, s.pepper)
	if err != nil {
		return IssuedAPIKey{}, err
	}

	now := s.clock.Now().UTC().Truncate(time.Millisecond)
	expiresAt := now.Add(expDur)
	var persisted domain.APIKey

	if err := s.uow.WithinTx(ctx, func(txCtx context.Context, clients ports.ClientRepository, keys ports.APIKeyRepository) error {
		c, err := clients.FindByCode(txCtx, strings.TrimSpace(in.ClientCode))
		if err != nil {
			return err
		}
		if !c.IsActive() {
			return domain.ErrClientDisabled
		}
		persisted = domain.APIKey{
			ID:            keyID,
			ClientID:      c.ID,
			Label:         label,
			Environment:   s.env,
			SecretDigest:  append([]byte(nil), digest[:]...),
			PepperVersion: s.pepperVer,
			Scopes:        scopes,
			Status:        domain.APIKeyStatusActive,
			ExpiresAt:     &expiresAt,
			CreatedAt:     now,
			UpdatedAt:     now,
		}
		return keys.Create(txCtx, persisted)
	}); err != nil {
		return IssuedAPIKey{}, err
	}

	s.log.Info("api key created",
		slog.String("event", logger.EventAPIKeyCreated),
		slog.String("client_id", persisted.ClientID),
		slog.String("api_key_id", persisted.ID),
		slog.String("label", persisted.Label),
	)
	return IssuedAPIKey{Key: persisted, Plaintext: plaintext}, nil
}

// ListAPIKeys returns metadata (without secrets/digests) for all keys belonging to clientCode.
func (s *Service) ListAPIKeys(ctx context.Context, clientCode string) ([]domain.APIKey, error) {
	c, err := s.clients.FindByCode(ctx, strings.TrimSpace(clientCode))
	if err != nil {
		return nil, err
	}
	keys, err := s.keys.ListByClientID(ctx, c.ID)
	if err != nil {
		return nil, err
	}
	for i := range keys {
		keys[i].SecretDigest = nil
	}
	return keys, nil
}

// RotateAPIKey issues a replacement key and shortens the old key's expiry to now+overlap in one transaction (§27.5).
func (s *Service) RotateAPIKey(ctx context.Context, oldKeyID string, overlap time.Duration) (IssuedAPIKey, error) {
	if overlap < 0 {
		return IssuedAPIKey{}, fmt.Errorf("%w: overlap must be >= 0", domain.ErrValidationFailed)
	}
	newKeyID, err := s.ids.NewID()
	if err != nil {
		return IssuedAPIKey{}, err
	}
	plaintext, digest, err := s.hasher.Generate(newKeyID, s.env, s.pepper)
	if err != nil {
		return IssuedAPIKey{}, err
	}

	now := s.clock.Now().UTC().Truncate(time.Millisecond)
	newExpiresAt := now.Add(s.defaultExp)
	oldNewExpiry := now.Add(overlap)
	var newKey domain.APIKey

	if err := s.uow.WithinTx(ctx, func(txCtx context.Context, clients ports.ClientRepository, keys ports.APIKeyRepository) error {
		oldKey, err := keys.FindByID(txCtx, strings.TrimSpace(oldKeyID))
		if err != nil {
			return err
		}
		if !oldKey.IsUsableAt(now) {
			return domain.ErrInvalidAPIKey
		}
		c, err := clients.FindByID(txCtx, oldKey.ClientID)
		if err != nil {
			return err
		}
		if !c.IsActive() {
			return domain.ErrClientDisabled
		}

		newKey = domain.APIKey{
			ID:            newKeyID,
			ClientID:      oldKey.ClientID,
			Label:         oldKey.Label,
			Environment:   oldKey.Environment,
			SecretDigest:  append([]byte(nil), digest[:]...),
			PepperVersion: s.pepperVer,
			Scopes:        append([]string(nil), oldKey.Scopes...),
			Status:        domain.APIKeyStatusActive,
			ExpiresAt:     &newExpiresAt,
			CreatedAt:     now,
			UpdatedAt:     now,
		}
		if err := keys.Create(txCtx, newKey); err != nil {
			return err
		}
		if overlap == 0 {
			return keys.Revoke(txCtx, oldKey.ID, now)
		}
		targetExpiry := oldNewExpiry
		if oldKey.ExpiresAt != nil && oldKey.ExpiresAt.Before(targetExpiry) {
			targetExpiry = *oldKey.ExpiresAt
		}
		return keys.UpdateExpiry(txCtx, oldKey.ID, targetExpiry, now)
	}); err != nil {
		return IssuedAPIKey{}, err
	}

	s.log.Info("api key rotated",
		slog.String("event", logger.EventAPIKeyRotated),
		slog.String("client_id", newKey.ClientID),
		slog.String("old_api_key_id", strings.TrimSpace(oldKeyID)),
		slog.String("api_key_id", newKey.ID),
	)
	return IssuedAPIKey{Key: newKey, Plaintext: plaintext}, nil
}

// RevokeAPIKey revokes an API key immediately.
func (s *Service) RevokeAPIKey(ctx context.Context, keyID, reason string) error {
	var clientID string
	now := s.clock.Now().UTC().Truncate(time.Millisecond)
	if err := s.uow.WithinTx(ctx, func(txCtx context.Context, _ ports.ClientRepository, keys ports.APIKeyRepository) error {
		k, err := keys.FindByID(txCtx, strings.TrimSpace(keyID))
		if err != nil {
			return err
		}
		clientID = k.ClientID
		return keys.Revoke(txCtx, k.ID, now)
	}); err != nil {
		return err
	}

	s.log.Info("api key revoked",
		slog.String("event", logger.EventAPIKeyRevoked),
		slog.String("client_id", clientID),
		slog.String("api_key_id", strings.TrimSpace(keyID)),
		slog.String("reason", strings.TrimSpace(reason)),
	)
	return nil
}

func validateScopes(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("%w: at least one scope is required", domain.ErrValidationFailed)
	}
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, s := range raw {
		s = strings.TrimSpace(s)
		if !domain.IsValidScope(s) {
			return nil, fmt.Errorf("%w: unsupported scope %q", domain.ErrValidationFailed, s)
		}
		if _, dup := seen[s]; !dup {
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}
	return out, nil
}
