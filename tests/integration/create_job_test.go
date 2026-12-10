//go:build integration

package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lathief/Antriaga/internal/adapters/outbound/mysql"
	"github.com/lathief/Antriaga/internal/adapters/outbound/system"
	"github.com/lathief/Antriaga/internal/application/jobs"
	"github.com/lathief/Antriaga/internal/application/ports"
	"github.com/lathief/Antriaga/internal/domain"
	"github.com/lathief/Antriaga/internal/platform/logger"
	"github.com/stretchr/testify/require"
)

type failingOutboxUOW struct {
	base ports.CreateJobUnitOfWork
	err  error
}

type failingOutboxRepo struct{ err error }

func (f failingOutboxRepo) Insert(context.Context, domain.OutboxEvent) error { return f.err }
func (f failingOutboxRepo) CountPendingGlobalBounded(context.Context, int) (int, error) {
	return 0, nil
}

func (u failingOutboxUOW) WithinTx(ctx context.Context, fn func(context.Context, ports.CreateJobTxRepos) error) error {
	return u.base.WithinTx(ctx, func(txCtx context.Context, tx ports.CreateJobTxRepos) error {
		tx.Outbox = failingOutboxRepo{err: u.err}
		return fn(txCtx, tx)
	})
}

func TestCreateJob_AtomicOutboxRollbackConcurrencyAndQuotas(t *testing.T) {
	env := newIsolatedMySQL(t)
	runMigrationsUp(t, env.DB)

	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Millisecond)
	clientID := uuid.Must(uuid.NewV7()).String()
	mustExec(t, env.DB, `INSERT INTO clients (id, code, name, status, created_at, updated_at) VALUES (?, 'c1', 'Client 1', 'active', ?, ?)`, clientID, now, now)

	var logBuf bytes.Buffer
	log := logger.New(logger.Options{
		Service: "antriaga", Component: "api", Environment: "test", Version: "dev", InstanceID: "it",
		Level: "info", Output: &logBuf,
	})

	jobRepo := mysql.NewJobRepository(env.DB)
	outboxRepo := mysql.NewOutboxRepository(env.DB)
	uow := mysql.NewCreateJobUnitOfWork(env.DB)
	reg := domain.NewCoreMVPRegistry()

	principal := domain.AuthPrincipal{ClientID: clientID, APIKeyID: "key-1", Scopes: []string{domain.ScopeJobsCreate}}
	emailBody := []byte(`{"type":"email.send","payload":{"to":"alice@example.com","subject":"Welcome","template":"welcome"}}`)

	// 1. Outbox insert failure rolls back job row AND logs NO job.accepted
	failSvc := jobs.NewCreateService(failingOutboxUOW{base: uow, err: errors.New("injected outbox failure")}, jobRepo, outboxRepo, system.UUIDv7Generator{}, reg, log, jobs.CreateConfig{})
	_, err := failSvc.Execute(ctx, jobs.CreateJobCommand{Principal: principal, RawBody: emailBody, RequestID: "req-fail"})
	require.Error(t, err)
	var jobCount, outboxCount int
	require.NoError(t, env.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM jobs`).Scan(&jobCount))
	require.NoError(t, env.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM outbox_events`).Scan(&outboxCount))
	require.Equal(t, 0, jobCount)
	require.Equal(t, 0, outboxCount)
	require.NotContains(t, logBuf.String(), logger.EventJobAccepted)

	// 2. Immediate job creates 1 queued job + 1 pending outbox immediately due (available_at <= UTC_TIMESTAMP(3))
	svc := jobs.NewCreateService(uow, jobRepo, outboxRepo, system.UUIDv7Generator{}, reg, log, jobs.CreateConfig{
		MaxOutstandingPerClient: 3,
		OutstandingHighWater:    5,
		OutboxHighWater:         5,
	})
	res, err := svc.Execute(ctx, jobs.CreateJobCommand{
		Principal: principal, RawBody: emailBody, IdempotencyKey: "imm-1", HasIdempKey: true, RequestID: "req-imm",
	})
	require.NoError(t, err)
	require.False(t, res.Replayed)
	require.Equal(t, domain.JobStatusQueued, res.Job.Status)
	require.Contains(t, logBuf.String(), logger.EventJobAccepted)

	var dueCount int
	require.NoError(t, env.DB.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM outbox_events WHERE job_id = ? AND enqueue_seq = 1 AND status = 'pending' AND available_at <= UTC_TIMESTAMP(3)`,
		res.Job.ID,
	).Scan(&dueCount))
	require.Equal(t, 1, dueCount, "new ready outbox must be immediately due per MySQL UTC_TIMESTAMP(3)")

	// 3. Concurrent duplicate submissions with same Idempotency-Key -> exactly 1 job row & 1 outbox row
	const workers = 6
	var wg sync.WaitGroup
	results := make([]jobs.CreateJobResult, workers)
	errs := make([]error, workers)
	start := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			results[idx], errs[idx] = svc.Execute(ctx, jobs.CreateJobCommand{
				Principal: principal, RawBody: emailBody, IdempotencyKey: "concurrent-key", HasIdempKey: true, RequestID: "req-conc",
			})
		}(i)
	}
	close(start)
	wg.Wait()

	firstID := ""
	for i := 0; i < workers; i++ {
		require.NoError(t, errs[i])
		if firstID == "" {
			firstID = results[i].Job.ID
		}
		require.Equal(t, firstID, results[i].Job.ID)
	}
	require.NoError(t, env.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM jobs WHERE idempotency_key = 'concurrent-key'`).Scan(&jobCount))
	require.NoError(t, env.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM outbox_events WHERE job_id = ?`, firstID).Scan(&outboxCount))
	require.Equal(t, 1, jobCount)
	require.Equal(t, 1, outboxCount)

	// 4. Scheduled job creates 0 outbox rows and counts toward per-client quota (active count now 3 == limit 3)
	schedBody := []byte(`{"type":"email.send","scheduled_at":"2035-01-01T00:00:00Z","payload":{"to":"alice@example.com","subject":"Later","template":"welcome"}}`)
	schedRes, err := svc.Execute(ctx, jobs.CreateJobCommand{Principal: principal, RawBody: schedBody, RequestID: "req-sched"})
	require.NoError(t, err)
	require.Equal(t, domain.JobStatusScheduled, schedRes.Job.Status)
	require.NoError(t, env.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM outbox_events WHERE job_id = ?`, schedRes.Job.ID).Scan(&outboxCount))
	require.Equal(t, 0, outboxCount)

	// 5. 4th active job for same client hits MaxOutstandingPerClient=3 -> ErrClientQueueLimitExceeded (429)
	_, err = svc.Execute(ctx, jobs.CreateJobCommand{Principal: principal, RawBody: emailBody, RequestID: "req-quota"})
	require.ErrorIs(t, err, domain.ErrClientQueueLimitExceeded)

	// Replay with existing key STILL succeeds even when client quota is full!
	replayRes, err := svc.Execute(ctx, jobs.CreateJobCommand{
		Principal: principal, RawBody: emailBody, IdempotencyKey: "imm-1", HasIdempKey: true, RequestID: "req-replay",
	})
	require.NoError(t, err)
	require.True(t, replayRes.Replayed)
	require.Equal(t, res.Job.ID, replayRes.Job.ID)
}

func TestCreateJob_IdempotencyCasesFixtureOnMySQL84(t *testing.T) {
	fixturePath := filepath.Join("..", "..", "docs", "examples", "idempotency-cases.json")
	raw, err := os.ReadFile(fixturePath)
	require.NoError(t, err)

	var fx struct {
		DefaultPayloadVersion uint16 `json:"default_payload_version"`
		DefaultMaxAttempts    int    `json:"default_max_attempts"`
		InitialMySQLTime      string `json:"initial_mysql_time"`
		Cases                 []struct {
			ID              string `json:"id"`
			SecondMySQLTime string `json:"second_mysql_time"`
			First           *struct {
				Key    string `json:"key"`
				Body   string `json:"body"`
				Expect string `json:"expect"`
			} `json:"first"`
			Second struct {
				Key    string `json:"key"`
				Body   string `json:"body"`
				Expect string `json:"expect"`
			} `json:"second"`
		} `json:"cases"`
	}
	require.NoError(t, json.Unmarshal(raw, &fx))
	initialTime, err := time.Parse(time.RFC3339Nano, fx.InitialMySQLTime)
	require.NoError(t, err)

	reg := domain.NewCoreMVPRegistry()

	for _, tc := range fx.Cases {
		t.Run(tc.ID, func(t *testing.T) {
			env := newIsolatedMySQL(t)
			runMigrationsUp(t, env.DB)

			ctx := context.Background()
			clientID := uuid.Must(uuid.NewV7()).String()
			mustExec(t, env.DB, `INSERT INTO clients (id, code, name, status, created_at, updated_at) VALUES (?, 'fx-c', 'Fixture Client', 'active', ?, ?)`, clientID, initialTime, initialTime)
			principal := domain.AuthPrincipal{ClientID: clientID, APIKeyID: "fx-key", Scopes: []string{domain.ScopeJobsCreate}}

			currentNow := initialTime
			svc := jobs.NewCreateService(
				mysql.NewCreateJobUnitOfWork(env.DB),
				mysql.NewJobRepository(env.DB),
				mysql.NewOutboxRepository(env.DB),
				system.UUIDv7Generator{},
				reg,
				nil,
				jobs.CreateConfig{
					DefaultPayloadVersion: fx.DefaultPayloadVersion,
					DefaultMaxAttempts:    fx.DefaultMaxAttempts,
				},
			)
			svc.WithNowOverride(func(context.Context) (time.Time, error) { return currentNow, nil })

			var firstJobID string
			if tc.First != nil {
				res1, err := svc.Execute(ctx, jobs.CreateJobCommand{
					Principal: principal, RawBody: []byte(tc.First.Body), IdempotencyKey: tc.First.Key, HasIdempKey: true, RequestID: "r1",
				})
				require.NoError(t, err)
				require.False(t, res1.Replayed)
				firstJobID = res1.Job.ID
			}

			if tc.SecondMySQLTime != "" {
				t2, err := time.Parse(time.RFC3339Nano, tc.SecondMySQLTime)
				require.NoError(t, err)
				currentNow = t2
			}

			res2, err := svc.Execute(ctx, jobs.CreateJobCommand{
				Principal: principal, RawBody: []byte(tc.Second.Body), IdempotencyKey: tc.Second.Key, HasIdempKey: true, RequestID: "r2",
			})
			switch tc.Second.Expect {
			case "same_job":
				require.NoError(t, err)
				require.True(t, res2.Replayed)
				require.Equal(t, firstJobID, res2.Job.ID)
			case "conflict_409":
				require.ErrorIs(t, err, domain.ErrIdempotencyConflict)
			case "create":
				require.NoError(t, err)
				require.False(t, res2.Replayed)
				require.NotEqual(t, firstJobID, res2.Job.ID)
			case "invalid_400":
				require.ErrorIs(t, err, domain.ErrDuplicateJSONKey)
			default:
				t.Fatalf("unexpected expectation %q", tc.Second.Expect)
			}
		})
	}
}
