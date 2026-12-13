package mysql

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/lathief/Antriaga/internal/application/ports"
	"github.com/lathief/Antriaga/internal/domain"
)

// JobRepository implements ports.JobRepository using pure database/sql (ADR-0002).
type JobRepository struct {
	exec dbExecutor
}

// NewJobRepository creates a JobRepository bound to db or tx.
func NewJobRepository(exec dbExecutor) *JobRepository {
	return &JobRepository{exec: exec}
}

const jobSelectColumns = `
	id, client_id, queue, type, payload, payload_version, result, status,
	attempts, max_attempts, enqueue_seq, scheduled_at, started_at, completed_at,
	lease_owner, lease_token, lease_expires_at, idempotency_key, request_hash,
	last_error_code, last_error_message, created_at, updated_at`

func (r *JobRepository) FindByID(ctx context.Context, clientID, jobID string) (*domain.Job, error) {
	row := r.exec.QueryRowContext(ctx,
		`SELECT `+jobSelectColumns+` FROM jobs WHERE id = ? AND client_id = ?`,
		jobID, clientID,
	)
	return scanJob(row)
}

func (r *JobRepository) FindByIdempotencyKey(ctx context.Context, clientID, idempotencyKey string) (*domain.Job, error) {
	row := r.exec.QueryRowContext(ctx,
		`SELECT `+jobSelectColumns+` FROM jobs WHERE client_id = ? AND idempotency_key = ?`,
		clientID, []byte(idempotencyKey),
	)
	return scanJob(row)
}

func (r *JobRepository) List(ctx context.Context, clientID string, filter ports.JobFilter) ([]domain.Job, int64, error) {
	where := []string{"client_id = ?"}
	args := []any{clientID}

	if filter.Queue != "" {
		where = append(where, "queue = ?")
		args = append(args, filter.Queue)
	}
	if filter.Status != "" {
		where = append(where, "status = ?")
		args = append(args, string(filter.Status))
	}
	whereClause := strings.Join(where, " AND ")

	var total int64
	if err := r.exec.QueryRowContext(ctx, `SELECT COUNT(*) FROM jobs WHERE `+whereClause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if total == 0 {
		return []domain.Job{}, 0, nil
	}

	offset := (filter.Page - 1) * filter.Limit
	listArgs := append(append([]any(nil), args...), filter.Limit, offset)
	rows, err := r.exec.QueryContext(ctx,
		`SELECT `+jobSelectColumns+` FROM jobs WHERE `+whereClause+` ORDER BY created_at DESC, id DESC LIMIT ? OFFSET ?`,
		listArgs...,
	)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()

	out := make([]domain.Job, 0, filter.Limit)
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *j)
	}
	return out, total, rows.Err()
}

func (r *JobRepository) CountActiveByClient(ctx context.Context, clientID string, limit int) (int, error) {
	var count int
	err := r.exec.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM (
			SELECT 1 FROM jobs
			WHERE client_id = ? AND status IN ('queued','scheduled','retrying','processing')
			LIMIT ?
		) AS active_client_jobs`,
		clientID, limit,
	).Scan(&count)
	return count, err
}

func (r *JobRepository) CountActiveGlobalBounded(ctx context.Context, limit int) (int, error) {
	var count int
	err := r.exec.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM (
			SELECT 1 FROM jobs
			WHERE status IN ('queued','scheduled','retrying','processing')
			LIMIT ?
		) AS active_global_jobs`,
		limit,
	).Scan(&count)
	return count, err
}

func (r *JobRepository) Insert(ctx context.Context, j domain.Job) error {
	var idempKey any
	if j.IdempotencyKey != nil {
		idempKey = []byte(*j.IdempotencyKey)
	}
	var reqHash any
	if j.RequestHash != nil {
		reqHash = *j.RequestHash
	}
	var resultVal any
	if len(j.Result) > 0 {
		resultVal = string(j.Result)
	}

	_, err := r.exec.ExecContext(ctx,
		`INSERT INTO jobs (
			id, client_id, queue, type, payload, payload_version, result, status,
			attempts, max_attempts, enqueue_seq, scheduled_at, started_at, completed_at,
			lease_owner, lease_token, lease_expires_at, idempotency_key, request_hash,
			last_error_code, last_error_message, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		j.ID, j.ClientID, j.Queue, j.Type, j.Payload, j.PayloadVersion, resultVal, string(j.Status),
		j.Attempts, j.MaxAttempts, j.EnqueueSeq, nullableTime(j.ScheduledAt), nullableTime(j.StartedAt), nullableTime(j.CompletedAt),
		nullableString(j.LeaseOwner), nullableString(j.LeaseToken), nullableTime(j.LeaseExpiresAt), idempKey, reqHash,
		nullableString(j.LastErrorCode), nullableString(j.LastErrorMessage), j.CreatedAt.UTC(), j.UpdatedAt.UTC(),
	)
	if err != nil {
		if IsDuplicateEntry(err) {
			return domain.ErrIdempotencyConflict
		}
		return err
	}
	return nil
}

func scanJob(s rowScanner) (*domain.Job, error) {
	var (
		j              domain.Job
		resultRaw      sql.NullString
		status         string
		scheduledAt    sql.NullTime
		startedAt      sql.NullTime
		completedAt    sql.NullTime
		leaseOwner     sql.NullString
		leaseToken     sql.NullString
		leaseExpiresAt sql.NullTime
		idempotencyRaw []byte
		requestHash    sql.NullString
		lastErrorCode  sql.NullString
		lastErrorMsg   sql.NullString
	)
	if err := s.Scan(
		&j.ID, &j.ClientID, &j.Queue, &j.Type, &j.Payload, &j.PayloadVersion, &resultRaw, &status,
		&j.Attempts, &j.MaxAttempts, &j.EnqueueSeq, &scheduledAt, &startedAt, &completedAt,
		&leaseOwner, &leaseToken, &leaseExpiresAt, &idempotencyRaw, &requestHash,
		&lastErrorCode, &lastErrorMsg, &j.CreatedAt, &j.UpdatedAt,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, domain.ErrJobNotFound
		}
		return nil, err
	}

	j.Status = domain.JobStatus(status)
	j.CreatedAt = j.CreatedAt.UTC()
	j.UpdatedAt = j.UpdatedAt.UTC()
	if resultRaw.Valid {
		j.Result = []byte(resultRaw.String)
	}
	if scheduledAt.Valid {
		t := scheduledAt.Time.UTC()
		j.ScheduledAt = &t
	}
	if startedAt.Valid {
		t := startedAt.Time.UTC()
		j.StartedAt = &t
	}
	if completedAt.Valid {
		t := completedAt.Time.UTC()
		j.CompletedAt = &t
	}
	if leaseOwner.Valid {
		v := leaseOwner.String
		j.LeaseOwner = &v
	}
	if leaseToken.Valid {
		v := leaseToken.String
		j.LeaseToken = &v
	}
	if leaseExpiresAt.Valid {
		t := leaseExpiresAt.Time.UTC()
		j.LeaseExpiresAt = &t
	}
	if idempotencyRaw != nil {
		v := string(idempotencyRaw)
		j.IdempotencyKey = &v
	}
	if requestHash.Valid {
		v := requestHash.String
		j.RequestHash = &v
	}
	if lastErrorCode.Valid {
		v := lastErrorCode.String
		j.LastErrorCode = &v
	}
	if lastErrorMsg.Valid {
		v := lastErrorMsg.String
		j.LastErrorMessage = &v
	}
	return &j, nil
}

func nullableString(s *string) any {
	if s == nil {
		return nil
	}
	return *s
}
