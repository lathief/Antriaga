package domain

import "time"

// ClientStatus represents the lifecycle state of an API client (§27.2).
type ClientStatus string

const (
	ClientStatusActive   ClientStatus = "active"
	ClientStatusDisabled ClientStatus = "disabled"
)

// Client represents an authenticated service caller (§27.2).
// AllowedJobTypes semantics:
//   - nil slice (SQL NULL): all registered job types are allowed
//   - empty non-nil slice (SQL []): no job types are allowed
//   - non-empty slice: explicit allowlist
type Client struct {
	ID              string
	Code            string
	Name            string
	Status          ClientStatus
	AllowedJobTypes []string
	CreatedAt       time.Time
	UpdatedAt       time.Time
	DisabledAt      *time.Time
}

// IsActive reports whether the client is active.
func (c Client) IsActive() bool {
	return c.Status == ClientStatusActive
}

// AllowsJobType checks client.allowed_job_types semantics (§10.1).
func (c Client) AllowsJobType(jobType string) bool {
	if c.AllowedJobTypes == nil {
		return true
	}
	for _, allowed := range c.AllowedJobTypes {
		if allowed == jobType {
			return true
		}
	}
	return false
}
