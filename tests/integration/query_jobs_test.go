//go:build integration

package integration

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lathief/Antriaga/internal/adapters/outbound/mysql"
	"github.com/lathief/Antriaga/internal/application/jobs"
	"github.com/lathief/Antriaga/internal/domain"
	"github.com/stretchr/testify/require"
)

func TestQueryJobs_ClientIsolationPaginationAndExplainIndexes(t *testing.T) {
	env := newIsolatedMySQL(t)
	runMigrationsUp(t, env.DB)

	ctx := context.Background()
	baseTime := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	clientA := uuid.Must(uuid.NewV7()).String()
	clientB := uuid.Must(uuid.NewV7()).String()

	mustExec(t, env.DB, `INSERT INTO clients (id, code, name, status, created_at, updated_at) VALUES (?, 'qa', 'Client QA', 'active', ?, ?)`, clientA, baseTime, baseTime)
	mustExec(t, env.DB, `INSERT INTO clients (id, code, name, status, created_at, updated_at) VALUES (?, 'qb', 'Client QB', 'active', ?, ?)`, clientB, baseTime, baseTime)

	// Seed 25 jobs across clients/queues/statuses so MySQL optimizer picks indexes cleanly
	var firstJobA, firstJobB string
	for i := 0; i < 25; i++ {
		id := uuid.Must(uuid.NewV7()).String()
		ts := baseTime.Add(time.Duration(i) * time.Second)
		cid := clientA
		if i%2 == 1 {
			cid = clientB
		}
		queue, jtype := "email", "email.send"
		if i%3 == 0 {
			queue, jtype = "webhook", "webhook.deliver"
		}
		status := "queued"
		if i%5 == 0 {
			status = "dead"
		}
		if cid == clientA && firstJobA == "" {
			firstJobA = id
		}
		if cid == clientB && firstJobB == "" {
			firstJobB = id
		}
		mustExec(t, env.DB,
			`INSERT INTO jobs (id, client_id, queue, type, payload, payload_version, status, attempts, max_attempts, enqueue_seq, created_at, updated_at)
			 VALUES (?, ?, ?, ?, '{}', 1, ?, 0, 5, 1, ?, ?)`,
			id, cid, queue, jtype, status, ts, ts,
		)
	}
	mustExec(t, env.DB,
		`INSERT INTO job_attempts (job_id, attempt_number, worker_id, lease_token, status, error_code, error_message, started_at, created_at)
		 VALUES (?, 1, 'w1', 'tok-a', 'retryable_failed', 'UPSTREAM_503', 'temporary error', ?, ?)`,
		firstJobA, baseTime, baseTime,
	)
	mustExec(t, env.DB,
		`INSERT INTO job_attempts (job_id, attempt_number, worker_id, lease_token, status, started_at, created_at)
		 VALUES (?, 1, 'w1', 'tok-b', 'completed', ?, ?)`,
		firstJobB, baseTime, baseTime,
	)
	mustExec(t, env.DB, `ANALYZE TABLE jobs`)

	svc := jobs.NewQueryService(mysql.NewJobRepository(env.DB), mysql.NewAttemptRepository(env.DB), domain.NewCoreMVPRegistry())
	pA := domain.AuthPrincipal{ClientID: clientA, APIKeyID: "ka", Scopes: []string{domain.ScopeJobsRead}}

	// Cross-client isolation
	_, err := svc.GetJob(ctx, pA, firstJobB)
	require.ErrorIs(t, err, domain.ErrJobNotFound)
	_, err = svc.GetJobAttempts(ctx, pA, firstJobB)
	require.ErrorIs(t, err, domain.ErrJobNotFound)

	// Owner read + attempts
	gotA, err := svc.GetJob(ctx, pA, firstJobA)
	require.NoError(t, err)
	require.Equal(t, firstJobA, gotA.ID)
	require.Empty(t, gotA.Payload)

	attsA, err := svc.GetJobAttempts(ctx, pA, firstJobA)
	require.NoError(t, err)
	require.Len(t, attsA, 1)
	require.Empty(t, attsA[0].LeaseToken)

	// Pagination & filtering scoped strictly to clientA
	listPage1, err := svc.ListJobs(ctx, pA, jobs.ListJobsQuery{Page: 1, Limit: 5})
	require.NoError(t, err)
	require.Equal(t, int64(13), listPage1.Total) // even indices 0,2,...,24 = 13 rows
	require.Len(t, listPage1.Jobs, 5)
	for _, j := range listPage1.Jobs {
		require.Equal(t, clientA, j.ClientID)
	}

	listFiltered, err := svc.ListJobs(ctx, pA, jobs.ListJobsQuery{Queue: "webhook", Status: "dead", Page: 1, Limit: 10})
	require.NoError(t, err)
	require.GreaterOrEqual(t, listFiltered.Total, int64(1))
	for _, j := range listFiltered.Jobs {
		require.Equal(t, clientA, j.ClientID)
		require.Equal(t, "webhook", j.Queue)
		require.Equal(t, domain.JobStatusDead, j.Status)
	}

	// Verify MySQL 8.4 EXPLAIN uses our client-scoped indexes (no full table scan)
	explainQueries := []struct {
		name         string
		sql          string
		args         []any
		allowedIndex []string
	}{
		{
			name:         "client_created",
			sql:          `EXPLAIN SELECT id FROM jobs WHERE client_id = ? ORDER BY created_at DESC LIMIT 20`,
			args:         []any{clientA},
			allowedIndex: []string{"idx_jobs_client_created", "idx_jobs_client_status", "idx_jobs_client_queue_status_created"},
		},
		{
			name:         "client_status",
			sql:          `EXPLAIN SELECT id FROM jobs WHERE client_id = ? AND status = ? ORDER BY created_at DESC LIMIT 20`,
			args:         []any{clientA, "dead"},
			allowedIndex: []string{"idx_jobs_client_status", "idx_jobs_client_queue_status_created"},
		},
		{
			name:         "client_queue_status",
			sql:          `EXPLAIN SELECT id FROM jobs WHERE client_id = ? AND queue = ? AND status = ? ORDER BY created_at DESC LIMIT 20`,
			args:         []any{clientA, "webhook", "dead"},
			allowedIndex: []string{"idx_jobs_client_queue_status_created", "idx_jobs_client_status"},
		},
	}

	for _, eq := range explainQueries {
		t.Run("explain_"+eq.name, func(t *testing.T) {
			rows, err := env.DB.QueryContext(ctx, eq.sql, eq.args...)
			require.NoError(t, err)
			defer func() { _ = rows.Close() }()
			require.True(t, rows.Next())

			cols, err := rows.Columns()
			require.NoError(t, err)
			rawVals := make([]sql.NullString, len(cols))
			dest := make([]any, len(cols))
			for i := range rawVals {
				dest[i] = &rawVals[i]
			}
			require.NoError(t, rows.Scan(dest...))

			keyIdx := -1
			for i, c := range cols {
				if c == "key" {
					keyIdx = i
					break
				}
			}
			require.GreaterOrEqual(t, keyIdx, 0)
			usedKey := rawVals[keyIdx].String
			require.Contains(t, eq.allowedIndex, usedKey, "expected index in %v, got %q", eq.allowedIndex, usedKey)
		})
	}
}
