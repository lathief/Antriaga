package ports

import (
	"context"
	"time"

	"github.com/lathief/Antriaga/internal/domain"
)

// Clock supplies UTC timestamps.
type Clock interface {
	Now() time.Time
}

// IDGenerator produces unique identifiers (UUIDv7).
type IDGenerator interface {
	NewID() (string, error)
}

// KeyHasher handles API key generation, parsing, and constant-time HMAC verification.
type KeyHasher interface {
	Generate(keyID, env string, pepper []byte) (plaintext string, digest [32]byte, err error)
	Verify(plaintext string, storedDigest, pepper []byte) bool
	DummyCompare(plaintext string, pepper []byte)
	Parse(raw string, maxLen int) (env string, keyID string, err error)
}

// ClientRepository manages client persistence.
type ClientRepository interface {
	Create(ctx context.Context, client domain.Client) error
	FindByCode(ctx context.Context, code string) (*domain.Client, error)
	FindByID(ctx context.Context, id string) (*domain.Client, error)
	FindByIDForUpdate(ctx context.Context, id string) (*domain.Client, error)
	List(ctx context.Context) ([]domain.Client, error)
	Disable(ctx context.Context, id string, disabledAt time.Time) error
}

// APIKeyWithClient pairs an APIKey row with its owning Client row from a single join lookup.
type APIKeyWithClient struct {
	Key    domain.APIKey
	Client domain.Client
}

// APIKeyRepository manages api_keys persistence.
type APIKeyRepository interface {
	Create(ctx context.Context, key domain.APIKey) error
	FindByID(ctx context.Context, id string) (*domain.APIKey, error)
	FindByIDWithClient(ctx context.Context, id string) (*APIKeyWithClient, error)
	ListByClientID(ctx context.Context, clientID string) ([]domain.APIKey, error)
	Revoke(ctx context.Context, id string, revokedAt time.Time) error
	UpdateExpiry(ctx context.Context, id string, expiresAt time.Time, updatedAt time.Time) error
}

// JobFilter specifies whitelisted pagination and filtering options for ListJobs.
type JobFilter struct {
	Queue  string
	Status domain.JobStatus
	Page   int
	Limit  int
}

// JobRepository handles owner-scoped job queries and mutations.
type JobRepository interface {
	FindByID(ctx context.Context, clientID, jobID string) (*domain.Job, error)
	FindByIdempotencyKey(ctx context.Context, clientID, idempotencyKey string) (*domain.Job, error)
	List(ctx context.Context, clientID string, filter JobFilter) ([]domain.Job, int64, error)
	CountActiveByClient(ctx context.Context, clientID string, limit int) (int, error)
	CountActiveGlobalBounded(ctx context.Context, limit int) (int, error)
	Insert(ctx context.Context, job domain.Job) error
}

// AttemptRepository reads execution attempts scoped to a job.
type AttemptRepository interface {
	ListByJobID(ctx context.Context, jobID string) ([]domain.Attempt, error)
}

// OutboxRepository manages transactional outbox inserts and bounded pending counts.
type OutboxRepository interface {
	Insert(ctx context.Context, event domain.OutboxEvent) error
	CountPendingGlobalBounded(ctx context.Context, limit int) (int, error)
}

// AdminUnitOfWork executes client/key mutations in a single READ COMMITTED MySQL transaction.
type AdminUnitOfWork interface {
	WithinTx(ctx context.Context, fn func(ctx context.Context, clients ClientRepository, keys APIKeyRepository) error) error
}

// CreateJobTxRepos bundles the transaction-scoped repositories and MySQL UTC clock used by CreateJob.
type CreateJobTxRepos struct {
	Clients ClientRepository
	Jobs    JobRepository
	Outbox  OutboxRepository
	DBNow   func(ctx context.Context) (time.Time, error)
}

// CreateJobUnitOfWork runs CreateJob steps in a READ COMMITTED transaction.
type CreateJobUnitOfWork interface {
	WithinTx(ctx context.Context, fn func(ctx context.Context, tx CreateJobTxRepos) error) error
}
