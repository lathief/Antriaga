package mysql

import (
	"context"
	"database/sql"

	"github.com/lathief/Antriaga/internal/domain"
)

// AttemptRepository implements ports.AttemptRepository using pure database/sql (ADR-0002).
type AttemptRepository struct {
	exec dbExecutor
}

// NewAttemptRepository creates an AttemptRepository bound to db or tx.
func NewAttemptRepository(exec dbExecutor) *AttemptRepository {
	return &AttemptRepository{exec: exec}
}

func (r *AttemptRepository) ListByJobID(ctx context.Context, jobID string) ([]domain.Attempt, error) {
	rows, err := r.exec.QueryContext(ctx,
		`SELECT id, job_id, attempt_number, worker_id, lease_token, status,
		        error_code, error_message, started_at, finished_at, duration_ms, created_at
		 FROM job_attempts
		 WHERE job_id = ?
		 ORDER BY attempt_number ASC`,
		jobID,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make([]domain.Attempt, 0)
	for rows.Next() {
		var (
			a          domain.Attempt
			status     string
			errCode    sql.NullString
			errMsg     sql.NullString
			finishedAt sql.NullTime
			durationMS sql.NullInt64
		)
		if err := rows.Scan(
			&a.ID, &a.JobID, &a.AttemptNumber, &a.WorkerID, &a.LeaseToken, &status,
			&errCode, &errMsg, &a.StartedAt, &finishedAt, &durationMS, &a.CreatedAt,
		); err != nil {
			return nil, err
		}
		a.Status = domain.AttemptStatus(status)
		a.StartedAt = a.StartedAt.UTC()
		a.CreatedAt = a.CreatedAt.UTC()
		if errCode.Valid {
			v := errCode.String
			a.ErrorCode = &v
		}
		if errMsg.Valid {
			v := errMsg.String
			a.ErrorMessage = &v
		}
		if finishedAt.Valid {
			t := finishedAt.Time.UTC()
			a.FinishedAt = &t
		}
		if durationMS.Valid {
			v := durationMS.Int64
			a.DurationMS = &v
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
