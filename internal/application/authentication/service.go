package authentication

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/lathief/Antriaga/internal/application/ports"
	"github.com/lathief/Antriaga/internal/domain"
	"github.com/lathief/Antriaga/internal/platform/logger"
)

// ErrAuthBackendUnavailable indicates the MySQL auth lookup failed (fail closed -> 503).
var ErrAuthBackendUnavailable = errors.New("authentication backend unavailable")

// Service verifies X-API-Key credentials against MySQL (§27.4).
type Service struct {
	keys        ports.APIKeyRepository
	hasher      ports.KeyHasher
	clock       ports.Clock
	log         *slog.Logger
	pepper      []byte
	expectedEnv string
	maxKeyLen   int
}

// Config configures the authentication Service.
type Config struct {
	Pepper              []byte
	ExpectedEnvironment string
	MaxKeyLength        int
}

// NewService constructs an authentication Service.
func NewService(
	keys ports.APIKeyRepository,
	hasher ports.KeyHasher,
	clock ports.Clock,
	log *slog.Logger,
	cfg Config,
) (*Service, error) {
	if len(cfg.Pepper) < 32 {
		return nil, errors.New("authentication: pepper must be at least 32 bytes")
	}
	if cfg.ExpectedEnvironment != "test" && cfg.ExpectedEnvironment != "live" {
		return nil, errors.New("authentication: expected environment must be test or live")
	}
	if cfg.MaxKeyLength <= 0 {
		cfg.MaxKeyLength = 256
	}
	if log == nil {
		log = slog.Default()
	}
	return &Service{
		keys:        keys,
		hasher:      hasher,
		clock:       clock,
		log:         log,
		pepper:      append([]byte(nil), cfg.Pepper...),
		expectedEnv: cfg.ExpectedEnvironment,
		maxKeyLen:   cfg.MaxKeyLength,
	}, nil
}

// Authenticate validates rawAPIKey and returns the verified AuthPrincipal.
// Unknown/invalid/revoked/expired/disabled credentials all return generic domain.ErrInvalidAPIKey.
// Backend lookup failures return ErrAuthBackendUnavailable (fail closed -> 503).
func (s *Service) Authenticate(ctx context.Context, rawAPIKey string) (domain.AuthPrincipal, error) {
	env, keyID, err := s.hasher.Parse(rawAPIKey, s.maxKeyLen)
	if err != nil {
		s.hasher.DummyCompare(rawAPIKey, s.pepper)
		s.logAuthFailed("", "", "malformed_key")
		return domain.AuthPrincipal{}, domain.ErrInvalidAPIKey
	}
	if env != s.expectedEnv {
		s.hasher.DummyCompare(rawAPIKey, s.pepper)
		s.logAuthFailed("", keyID, "environment_mismatch")
		return domain.AuthPrincipal{}, domain.ErrInvalidAPIKey
	}

	row, err := s.keys.FindByIDWithClient(ctx, keyID)
	if err != nil {
		if errors.Is(err, domain.ErrAPIKeyNotFound) || errors.Is(err, domain.ErrClientNotFound) {
			s.hasher.DummyCompare(rawAPIKey, s.pepper)
			s.logAuthFailed("", keyID, "not_found")
			return domain.AuthPrincipal{}, domain.ErrInvalidAPIKey
		}
		s.logAuthFailed("", keyID, "backend_unavailable")
		return domain.AuthPrincipal{}, fmt.Errorf("%w: %v", ErrAuthBackendUnavailable, err)
	}

	digestOK := s.hasher.Verify(rawAPIKey, row.Key.SecretDigest, s.pepper)
	now := s.clock.Now().UTC()
	if !digestOK {
		s.logAuthFailed(row.Client.ID, row.Key.ID, "digest_mismatch")
		return domain.AuthPrincipal{}, domain.ErrInvalidAPIKey
	}
	if row.Key.Environment != s.expectedEnv {
		s.logAuthFailed(row.Client.ID, row.Key.ID, "environment_mismatch")
		return domain.AuthPrincipal{}, domain.ErrInvalidAPIKey
	}
	if !row.Client.IsActive() {
		s.logAuthFailed(row.Client.ID, row.Key.ID, "client_disabled")
		return domain.AuthPrincipal{}, domain.ErrInvalidAPIKey
	}
	if !row.Key.IsUsableAt(now) {
		s.logAuthFailed(row.Client.ID, row.Key.ID, "key_inactive_or_expired")
		return domain.AuthPrincipal{}, domain.ErrInvalidAPIKey
	}

	return domain.AuthPrincipal{
		ClientID: row.Client.ID,
		APIKeyID: row.Key.ID,
		Scopes:   append([]string(nil), row.Key.Scopes...),
	}, nil
}

func (s *Service) logAuthFailed(clientID, keyID, reason string) {
	s.log.Warn("api key authentication failed",
		slog.String("event", logger.EventAPIKeyAuthFailed),
		slog.String("client_id", clientID),
		slog.String("api_key_id", keyID),
		slog.String("auth_result", "denied"),
		slog.String("reason_code", reason),
	)
}
