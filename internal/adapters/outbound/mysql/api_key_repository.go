package mysql

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/lathief/Antriaga/internal/application/ports"
	"github.com/lathief/Antriaga/internal/domain"
)

// APIKeyRepository implements ports.APIKeyRepository with pure database/sql (ADR-0002).
type APIKeyRepository struct {
	exec dbExecutor
}

// NewAPIKeyRepository creates an APIKeyRepository bound to db or tx.
func NewAPIKeyRepository(exec dbExecutor) *APIKeyRepository {
	return &APIKeyRepository{exec: exec}
}

func (r *APIKeyRepository) Create(ctx context.Context, k domain.APIKey) error {
	scopesJSON, err := json.Marshal(k.Scopes)
	if err != nil {
		return err
	}
	_, err = r.exec.ExecContext(ctx,
		`INSERT INTO api_keys (id, client_id, label, environment, secret_digest, pepper_version, scopes, status, expires_at, revoked_at, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		k.ID, k.ClientID, k.Label, k.Environment, k.SecretDigest, k.PepperVersion,
		string(scopesJSON), string(k.Status),
		nullableTime(k.ExpiresAt), nullableTime(k.RevokedAt),
		k.CreatedAt.UTC(), k.UpdatedAt.UTC(),
	)
	return err
}

func (r *APIKeyRepository) FindByID(ctx context.Context, id string) (*domain.APIKey, error) {
	row := r.exec.QueryRowContext(ctx,
		`SELECT id, client_id, label, environment, secret_digest, pepper_version, scopes, status, expires_at, revoked_at, created_at, updated_at
		 FROM api_keys WHERE id = ?`,
		id,
	)
	return scanAPIKey(row)
}

func (r *APIKeyRepository) FindByIDWithClient(ctx context.Context, id string) (*ports.APIKeyWithClient, error) {
	row := r.exec.QueryRowContext(ctx,
		`SELECT k.id, k.client_id, k.label, k.environment, k.secret_digest, k.pepper_version, k.scopes, k.status, k.expires_at, k.revoked_at, k.created_at, k.updated_at,
		        c.id, c.code, c.name, c.status, c.allowed_job_types, c.created_at, c.updated_at, c.disabled_at
		 FROM api_keys k
		 INNER JOIN clients c ON c.id = k.client_id
		 WHERE k.id = ?`,
		id,
	)

	var (
		k          domain.APIKey
		kStatus    string
		scopesRaw  string
		expiresAt  sql.NullTime
		revokedAt  sql.NullTime
		c          domain.Client
		cStatus    string
		allowedRaw sql.NullString
		disabledAt sql.NullTime
	)
	err := row.Scan(
		&k.ID, &k.ClientID, &k.Label, &k.Environment, &k.SecretDigest, &k.PepperVersion, &scopesRaw, &kStatus, &expiresAt, &revokedAt, &k.CreatedAt, &k.UpdatedAt,
		&c.ID, &c.Code, &c.Name, &cStatus, &allowedRaw, &c.CreatedAt, &c.UpdatedAt, &disabledAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, domain.ErrAPIKeyNotFound
		}
		return nil, err
	}

	if err := json.Unmarshal([]byte(scopesRaw), &k.Scopes); err != nil {
		return nil, err
	}
	k.Status = domain.APIKeyStatus(kStatus)
	k.CreatedAt = k.CreatedAt.UTC()
	k.UpdatedAt = k.UpdatedAt.UTC()
	if expiresAt.Valid {
		t := expiresAt.Time.UTC()
		k.ExpiresAt = &t
	}
	if revokedAt.Valid {
		t := revokedAt.Time.UTC()
		k.RevokedAt = &t
	}

	c.Status = domain.ClientStatus(cStatus)
	c.CreatedAt = c.CreatedAt.UTC()
	c.UpdatedAt = c.UpdatedAt.UTC()
	if disabledAt.Valid {
		t := disabledAt.Time.UTC()
		c.DisabledAt = &t
	}
	if allowedRaw.Valid {
		list, err := unmarshalAllowedJobTypes(allowedRaw.String)
		if err != nil {
			return nil, err
		}
		c.AllowedJobTypes = list
	}

	return &ports.APIKeyWithClient{Key: k, Client: c}, nil
}

func (r *APIKeyRepository) ListByClientID(ctx context.Context, clientID string) ([]domain.APIKey, error) {
	rows, err := r.exec.QueryContext(ctx,
		`SELECT id, client_id, label, environment, secret_digest, pepper_version, scopes, status, expires_at, revoked_at, created_at, updated_at
		 FROM api_keys WHERE client_id = ? ORDER BY created_at ASC, id ASC`,
		clientID,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []domain.APIKey
	for rows.Next() {
		k, err := scanAPIKey(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *k)
	}
	return out, rows.Err()
}

func (r *APIKeyRepository) Revoke(ctx context.Context, id string, revokedAt time.Time) error {
	ts := revokedAt.UTC()
	res, err := r.exec.ExecContext(ctx,
		`UPDATE api_keys SET status = ?, revoked_at = ?, updated_at = ? WHERE id = ?`,
		string(domain.APIKeyStatusRevoked), ts, ts, id,
	)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return domain.ErrAPIKeyNotFound
	}
	return nil
}

func (r *APIKeyRepository) UpdateExpiry(ctx context.Context, id string, expiresAt time.Time, updatedAt time.Time) error {
	res, err := r.exec.ExecContext(ctx,
		`UPDATE api_keys SET expires_at = ?, updated_at = ? WHERE id = ?`,
		expiresAt.UTC(), updatedAt.UTC(), id,
	)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return domain.ErrAPIKeyNotFound
	}
	return nil
}

func scanAPIKey(s rowScanner) (*domain.APIKey, error) {
	var (
		k         domain.APIKey
		status    string
		scopesRaw string
		expiresAt sql.NullTime
		revokedAt sql.NullTime
	)
	if err := s.Scan(
		&k.ID, &k.ClientID, &k.Label, &k.Environment, &k.SecretDigest, &k.PepperVersion,
		&scopesRaw, &status, &expiresAt, &revokedAt, &k.CreatedAt, &k.UpdatedAt,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, domain.ErrAPIKeyNotFound
		}
		return nil, err
	}
	if err := json.Unmarshal([]byte(scopesRaw), &k.Scopes); err != nil {
		return nil, err
	}
	k.Status = domain.APIKeyStatus(status)
	k.CreatedAt = k.CreatedAt.UTC()
	k.UpdatedAt = k.UpdatedAt.UTC()
	if expiresAt.Valid {
		t := expiresAt.Time.UTC()
		k.ExpiresAt = &t
	}
	if revokedAt.Valid {
		t := revokedAt.Time.UTC()
		k.RevokedAt = &t
	}
	return &k, nil
}
