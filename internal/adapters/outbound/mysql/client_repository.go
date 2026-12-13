package mysql

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/lathief/Antriaga/internal/domain"
)

// ClientRepository implements ports.ClientRepository with pure database/sql (ADR-0002).
type ClientRepository struct {
	exec dbExecutor
}

// NewClientRepository creates a ClientRepository bound to db or tx.
func NewClientRepository(exec dbExecutor) *ClientRepository {
	return &ClientRepository{exec: exec}
}

func (r *ClientRepository) Create(ctx context.Context, c domain.Client) error {
	allowedJSON, err := marshalAllowedJobTypes(c.AllowedJobTypes)
	if err != nil {
		return err
	}
	_, err = r.exec.ExecContext(ctx,
		`INSERT INTO clients (id, code, name, status, allowed_job_types, created_at, updated_at, disabled_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		c.ID, c.Code, c.Name, string(c.Status), allowedJSON,
		c.CreatedAt.UTC(), c.UpdatedAt.UTC(), nullableTime(c.DisabledAt),
	)
	if err != nil {
		if IsDuplicateEntry(err) {
			return domain.ErrClientCodeConflict
		}
		return err
	}
	return nil
}

func (r *ClientRepository) FindByCode(ctx context.Context, code string) (*domain.Client, error) {
	row := r.exec.QueryRowContext(ctx,
		`SELECT id, code, name, status, allowed_job_types, created_at, updated_at, disabled_at
		 FROM clients WHERE code = ?`,
		code,
	)
	return scanClient(row)
}

func (r *ClientRepository) FindByID(ctx context.Context, id string) (*domain.Client, error) {
	row := r.exec.QueryRowContext(ctx,
		`SELECT id, code, name, status, allowed_job_types, created_at, updated_at, disabled_at
		 FROM clients WHERE id = ?`,
		id,
	)
	return scanClient(row)
}

func (r *ClientRepository) FindByIDForUpdate(ctx context.Context, id string) (*domain.Client, error) {
	row := r.exec.QueryRowContext(ctx,
		`SELECT id, code, name, status, allowed_job_types, created_at, updated_at, disabled_at
		 FROM clients WHERE id = ? FOR UPDATE`,
		id,
	)
	return scanClient(row)
}

func (r *ClientRepository) List(ctx context.Context) ([]domain.Client, error) {
	rows, err := r.exec.QueryContext(ctx,
		`SELECT id, code, name, status, allowed_job_types, created_at, updated_at, disabled_at
		 FROM clients ORDER BY created_at ASC, id ASC`,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []domain.Client
	for rows.Next() {
		c, err := scanClient(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, rows.Err()
}

func (r *ClientRepository) Disable(ctx context.Context, id string, disabledAt time.Time) error {
	ts := disabledAt.UTC()
	res, err := r.exec.ExecContext(ctx,
		`UPDATE clients SET status = ?, disabled_at = ?, updated_at = ? WHERE id = ?`,
		string(domain.ClientStatusDisabled), ts, ts, id,
	)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return domain.ErrClientNotFound
	}
	return nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanClient(s rowScanner) (*domain.Client, error) {
	var (
		c          domain.Client
		status     string
		allowedRaw sql.NullString
		disabledAt sql.NullTime
	)
	if err := s.Scan(&c.ID, &c.Code, &c.Name, &status, &allowedRaw, &c.CreatedAt, &c.UpdatedAt, &disabledAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, domain.ErrClientNotFound
		}
		return nil, err
	}
	c.Status = domain.ClientStatus(status)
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
	return &c, nil
}

func marshalAllowedJobTypes(types []string) (any, error) {
	if types == nil {
		return nil, nil
	}
	b, err := json.Marshal(types)
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

func unmarshalAllowedJobTypes(raw string) ([]string, error) {
	var list []string
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		return nil, err
	}
	if list == nil {
		list = []string{}
	}
	return list, nil
}

func nullableTime(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UTC()
}
