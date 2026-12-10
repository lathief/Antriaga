package domain

import "time"

// APIKeyStatus represents the lifecycle state of an API key (§27.2).
type APIKeyStatus string

const (
	APIKeyStatusActive  APIKeyStatus = "active"
	APIKeyStatusRevoked APIKeyStatus = "revoked"
)

// Standard API scopes (§27.4).
const (
	ScopeJobsCreate  = "jobs:create"
	ScopeJobsRead    = "jobs:read"
	ScopeJobsRequeue = "jobs:requeue" // P1
)

// IsValidScope reports whether scope is a recognized MVP/P1 scope.
func IsValidScope(scope string) bool {
	switch scope {
	case ScopeJobsCreate, ScopeJobsRead, ScopeJobsRequeue:
		return true
	default:
		return false
	}
}

// APIKey represents a hashed client credential stored in MySQL (§27.2).
type APIKey struct {
	ID            string
	ClientID      string
	Label         string
	Environment   string
	SecretDigest  []byte
	PepperVersion uint16
	Scopes        []string
	Status        APIKeyStatus
	ExpiresAt     *time.Time
	RevokedAt     *time.Time
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// HasScope reports whether the key grants the requested scope.
func (k APIKey) HasScope(scope string) bool {
	for _, s := range k.Scopes {
		if s == scope {
			return true
		}
	}
	return false
}

// IsUsableAt reports whether the key is active, not revoked, and not expired at now (UTC).
func (k APIKey) IsUsableAt(now time.Time) bool {
	if k.Status != APIKeyStatusActive || k.RevokedAt != nil {
		return false
	}
	if k.ExpiresAt != nil && !now.Before(*k.ExpiresAt) {
		return false
	}
	return true
}

// AuthPrincipal is the verified identity passed from HTTP middleware to application use cases.
type AuthPrincipal struct {
	ClientID string
	APIKeyID string
	Scopes   []string
}

// HasScope reports whether the principal has the requested scope.
func (p AuthPrincipal) HasScope(scope string) bool {
	for _, s := range p.Scopes {
		if s == scope {
			return true
		}
	}
	return false
}
