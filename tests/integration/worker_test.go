//go:build integration

package integration

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lathief/Antriaga/internal/adapters/outbound/handlers"
	"github.com/lathief/Antriaga/internal/adapters/outbound/mysql"
	"github.com/lathief/Antriaga/internal/adapters/outbound/redisstreams"
	"github.com/lathief/Antriaga/internal/adapters/outbound/system"
	"github.com/lathief/Antriaga/internal/application/dispatcher"
	"github.com/lathief/Antriaga/internal/application/jobs"
	"github.com/lathief/Antriaga/internal/application/ports"
	"github.com/lathief/Antriaga/internal/application/worker"
	"github.com/lathief/Antriaga/internal/domain"
	"github.com/lathief/Antriaga/internal/platform/logger"
	"github.com/stretchr/testify/require"
)

func TestM2EndToEndEmailAndWebhookPrecisionIntegration(t *testing.T) {
	dbEnv := newIsolatedMySQL(t)
	runMigrationsUp(t, dbEnv.DB)
	redisEnv := newIsolatedRedis(t)

	ctx := context.Background()
	ids := system.UUIDv7Generator{}
	clientID, err := ids.NewID()
	require.NoError(t, err)
	seedClientForIntegration(t, dbEnv, clientID)

	const signingSecret = "integration-webhook-secret-v1"
	var (
		mailerCalls  atomic.Int32
		webhookBody  atomic.Value
		webhookValid atomic.Bool
	)

	mockMailer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mailerCalls.Add(1)
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"status":"sent","message_id":"mail-e2e-1"}`))
	}))
	defer mockMailer.Close()

	mockWebhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		ts := r.Header.Get("X-Antriaga-Timestamp")
		sig := r.Header.Get("X-Antriaga-Signature")
		mac := hmac.New(sha256.New, []byte(signingSecret))
		_, _ = mac.Write([]byte(ts))
		_, _ = mac.Write([]byte("."))
		_, _ = mac.Write(raw)
		expected := "v1=" + hex.EncodeToString(mac.Sum(nil))
		if !hmac.Equal([]byte(sig), []byte(expected)) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		webhookValid.Store(true)
		webhookBody.Store(string(raw))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"delivered","delivery_id":"wh-e2e-1"}`))
	}))
	defer mockWebhook.Close()

	createSvc := jobs.NewCreateService(
		mysql.NewCreateJobUnitOfWork(dbEnv.DB),
		mysql.NewJobRepository(dbEnv.DB),
		mysql.NewOutboxRepository(dbEnv.DB),
		ids,
		domain.NewCoreMVPRegistry(),
		slog.New(slog.NewJSONHandler(io.Discard, nil)),
		jobs.CreateConfig{DefaultPayloadVersion: 1, DefaultMaxAttempts: 5, MaxOutstandingPerClient: 100, OutstandingHighWater: 1000, OutboxHighWater: 1000},
	)

	emailRes, err := createSvc.Execute(ctx, jobs.CreateJobCommand{
		Principal: domain.AuthPrincipal{ClientID: clientID, Scopes: []string{"jobs:write"}},
		RawBody:   []byte(`{"type":"email.send","payload":{"to":"e2e@example.com","subject":"M2","template":"welcome"}}`),
	})
	require.NoError(t, err)

	whRes, err := createSvc.Execute(ctx, jobs.CreateJobCommand{
		Principal: domain.AuthPrincipal{ClientID: clientID, Scopes: []string{"jobs:write"}},
		RawBody:   []byte(`{"type":"webhook.deliver","payload":{"event":"order.completed","reference_id":"ORD-9","data":{"big_id":9007199254740993,"precise":0.123456789012345678901}}}`),
	})
	require.NoError(t, err)

	streamClient := redisstreams.NewFromClient(redisEnv.Client, redisEnv.Group, redisEnv.StreamPrefix)
	queues := []string{domain.QueueEmail, domain.QueueWebhook}
	require.NoError(t, streamClient.EnsureGroups(ctx, queues))

	dispSvc := dispatcher.NewService(
		mysql.NewOutboxStore(dbEnv.DB),
		streamClient,
		ids,
		slog.New(slog.NewJSONHandler(io.Discard, nil)),
		nil,
		dispatcher.Config{Owner: "disp-e2e", PollInterval: 50 * time.Millisecond, LeaseTTL: 30 * time.Second, PublishTimeout: 5 * time.Second, Queues: queues},
	)
	for i := 0; i < 2; i++ {
		processed, dErr := dispSvc.DispatchOne(ctx)
		require.NoError(t, dErr)
		require.True(t, processed)
	}

	handlerReg := worker.NewHandlerRegistry()
	handlerReg.Register(domain.JobTypeEmailSend, 1, handlers.NewEmailHandler(mockMailer.URL, mockMailer.Client()))
	handlerReg.Register(domain.JobTypeWebhookDeliver, 1, handlers.NewWebhookHandler(mockWebhook.URL, signingSecret, mockWebhook.Client()))

	workerSvc := worker.NewService(
		streamClient,
		mysql.NewJobExecutionStore(dbEnv.DB),
		handlerReg,
		ids,
		slog.New(slog.NewJSONHandler(io.Discard, nil)),
		nil,
		worker.Config{
			WorkerID:          "worker-e2e-1",
			Queues:            queues,
			Concurrency:       4,
			ConsumeBatchMax:   4,
			ReadBlockDuration: 200 * time.Millisecond,
			ExecutionTimeout:  10 * time.Second,
			LeaseTTL:          30 * time.Second,
			HeartbeatInterval: 10 * time.Second,
			ShutdownGrace:     5 * time.Second,
			RetryPolicy:       domain.RetryPolicy{BaseDelay: 5 * time.Second, MaxDelay: 1 * time.Minute},
		},
	)

	runCtx, cancelWorker := context.WithCancel(ctx)
	workerDone := make(chan error, 1)
	go func() {
		workerDone <- workerSvc.Run(runCtx)
	}()

	// Wait until both jobs reach completed.
	principal := domain.AuthPrincipal{ClientID: clientID, Scopes: []string{"jobs:read", "jobs:write"}}
	querySvc := jobs.NewQueryService(mysql.NewJobRepository(dbEnv.DB), mysql.NewAttemptRepository(dbEnv.DB), domain.NewCoreMVPRegistry())
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		eJob, err1 := querySvc.GetJob(ctx, principal, emailRes.Job.ID)
		wJob, err2 := querySvc.GetJob(ctx, principal, whRes.Job.ID)
		require.NoError(t, err1)
		require.NoError(t, err2)
		if eJob.Status == domain.JobStatusCompleted && wJob.Status == domain.JobStatusCompleted {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	cancelWorker()
	require.NoError(t, <-workerDone)

	// Assert durable DB state & attempts.
	eJob, err := querySvc.GetJob(ctx, principal, emailRes.Job.ID)
	require.NoError(t, err)
	require.Equal(t, domain.JobStatusCompleted, eJob.Status)
	require.Equal(t, 1, eJob.Attempts)
	require.Equal(t, int32(1), mailerCalls.Load())

	wJob, err := querySvc.GetJob(ctx, principal, whRes.Job.ID)
	require.NoError(t, err)
	require.Equal(t, domain.JobStatusCompleted, wJob.Status)
	require.Equal(t, 1, wJob.Attempts)
	require.True(t, webhookValid.Load(), "mock webhook must validate HMAC v1 signature")

	rawWh, _ := webhookBody.Load().(string)
	require.Contains(t, rawWh, "9007199254740993")
	require.Contains(t, rawWh, "0.123456789012345678901")

	attempts, err := querySvc.GetJobAttempts(ctx, principal, whRes.Job.ID)
	require.NoError(t, err)
	require.Len(t, attempts, 1)
	require.Equal(t, domain.AttemptStatusCompleted, attempts[0].Status)
	require.NotNil(t, attempts[0].FinishedAt)

	// Verify Redis PEL is empty (both messages ACKed after DB commit).
	for _, q := range queues {
		pending, err := redisEnv.Client.XPending(ctx, streamClient.StreamKey(q), redisEnv.Group).Result()
		require.NoError(t, err)
		require.Equal(t, int64(0), pending.Count, "PEL should be empty for queue %s", q)
	}
}

// Verification matrix: "Finalisasi worker terlambat" & §29.3 #5.
// Expired lease with matching token (before reaper runs) rejects heartbeat and all 3 finalization paths
// with ErrLostLease, leaves DB/attempt untouched, and keeps Redis message in PEL without transition log.
func TestWorkerLateHeartbeatAndFinalizeRejectedAfterLeaseExpiryIntegration(t *testing.T) {
	dbEnv := newIsolatedMySQL(t)
	runMigrationsUp(t, dbEnv.DB)
	redisEnv := newIsolatedRedis(t)

	ctx := context.Background()
	ids := system.UUIDv7Generator{}
	clientID, _ := ids.NewID()
	seedClientForIntegration(t, dbEnv, clientID)

	createSvc := jobs.NewCreateService(
		mysql.NewCreateJobUnitOfWork(dbEnv.DB),
		mysql.NewJobRepository(dbEnv.DB),
		mysql.NewOutboxRepository(dbEnv.DB),
		ids,
		domain.NewCoreMVPRegistry(),
		slog.New(slog.NewJSONHandler(io.Discard, nil)),
		jobs.CreateConfig{DefaultPayloadVersion: 1, DefaultMaxAttempts: 5, MaxOutstandingPerClient: 100, OutstandingHighWater: 1000, OutboxHighWater: 1000},
	)
	created, err := createSvc.Execute(ctx, jobs.CreateJobCommand{
		Principal: domain.AuthPrincipal{ClientID: clientID, Scopes: []string{"jobs:write"}},
		RawBody:   []byte(`{"type":"email.send","payload":{"to":"late@example.com","subject":"Late","template":"welcome"}}`),
	})
	require.NoError(t, err)

	execStore := mysql.NewJobExecutionStore(dbEnv.DB)
	tok, _ := ids.NewID()
	claim, err := execStore.ClaimJob(ctx, created.Job.ID, domain.QueueEmail, 1, "worker-late", tok, 100*time.Millisecond)
	require.NoError(t, err)
	require.Equal(t, ports.ClaimOutcomeClaimed, claim.Outcome)

	// Wait until MySQL UTC_TIMESTAMP(3) >= lease_expires_at (token still matches; reaper has NOT run).
	waitUntilExpired(t, dbEnv.DB, created.Job.ID)

	_, hbErr := execStore.Heartbeat(ctx, created.Job.ID, tok, 30*time.Second)
	require.ErrorIs(t, hbErr, domain.ErrLostLease)

	_, err = execStore.FinishCompleted(ctx, created.Job.ID, claim.AttemptNumber, tok, []byte(`{"ok":true}`), claim.StartedAt)
	require.ErrorIs(t, err, domain.ErrLostLease)

	_, err = execStore.FinishRetry(ctx, created.Job.ID, claim.AttemptNumber, tok, "UPSTREAM_UNAVAILABLE", "503", 5*time.Second, claim.StartedAt)
	require.ErrorIs(t, err, domain.ErrLostLease)

	_, err = execStore.FinishDead(ctx, created.Job.ID, claim.AttemptNumber, tok, "INVALID", "400", claim.StartedAt)
	require.ErrorIs(t, err, domain.ErrLostLease)

	// Verify job & attempt remained untouched in processing state.
	var jobStatus, attemptStatus, storedTok string
	require.NoError(t, dbEnv.DB.QueryRowContext(ctx, `SELECT status, lease_token FROM jobs WHERE id = ?`, created.Job.ID).Scan(&jobStatus, &storedTok))
	require.Equal(t, "processing", jobStatus)
	require.Equal(t, tok, storedTok)

	require.NoError(t, dbEnv.DB.QueryRowContext(ctx, `SELECT status FROM job_attempts WHERE job_id = ? AND attempt_number = 1`, created.Job.ID).Scan(&attemptStatus))
	require.Equal(t, "processing", attemptStatus)

	// Also prove end-to-end worker leaves message un-ACKed in PEL when lease expires during handler execution.
	created2, err := createSvc.Execute(ctx, jobs.CreateJobCommand{
		Principal: domain.AuthPrincipal{ClientID: clientID, Scopes: []string{"jobs:write"}},
		RawBody:   []byte(`{"type":"email.send","payload":{"to":"late2@example.com","subject":"Late2","template":"welcome"}}`),
	})
	require.NoError(t, err)

	streamClient := redisstreams.NewFromClient(redisEnv.Client, redisEnv.Group, redisEnv.StreamPrefix)
	require.NoError(t, streamClient.EnsureGroups(ctx, []string{domain.QueueEmail}))
	streamID, err := streamClient.Publish(ctx, domain.QueueEmail, ports.StreamEnvelope{
		EventID: "evt-late-2", JobID: created2.Job.ID, Queue: domain.QueueEmail, EnqueueSeq: 1, SchemaVersion: 1,
	})
	require.NoError(t, err)
	msgs, err := streamClient.ReadGroup(ctx, "worker-late-2", []string{domain.QueueEmail}, 1, 500*time.Millisecond)
	require.NoError(t, err)
	require.Len(t, msgs, 1)
	require.Equal(t, streamID, msgs[0].StreamID)

	var logBuf bytes.Buffer
	reg := worker.NewHandlerRegistry()
	reg.Register(domain.JobTypeEmailSend, 1, handlerFuncImpl(func(_ context.Context, _ ports.JobExecution) ([]byte, error) {
		// Sleep longer than 100ms leaseTTL (with heartbeat interval > sleep) so FinishCompleted sees expired lease.
		waitUntilExpired(t, dbEnv.DB, created2.Job.ID)
		return []byte(`{"ok":true}`), nil
	}))
	wSvc := worker.NewService(
		streamClient, execStore, reg, ids,
		slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug})),
		nil,
		worker.Config{
			WorkerID:          "worker-late-2",
			Queues:            []string{domain.QueueEmail},
			Concurrency:       1,
			LeaseTTL:          100 * time.Millisecond,
			HeartbeatInterval: 10 * time.Second, // disabled during test so lease expires before finalize
			ExecutionTimeout:  5 * time.Second,
		},
	)
	wSvc.ProcessMessage(ctx, msgs[0])

	// Message MUST remain in PEL and log must show worker.lease_lost without job.completed.
	pending, err := redisEnv.Client.XPending(ctx, streamClient.StreamKey(domain.QueueEmail), redisEnv.Group).Result()
	require.NoError(t, err)
	require.Equal(t, int64(1), pending.Count)
	require.Contains(t, logBuf.String(), logger.EventWorkerLeaseLost)
	require.NotContains(t, logBuf.String(), logger.EventJobCompleted)
}

// §29.3 #9: Transaction B starts FinishCompleted while lease is still active, blocks on Tx A's row lock,
// lease expires while B waits on lock, A releases lock untouched -> B reads post-lock UTC_TIMESTAMP(3) and rejects with ErrLostLease.
func TestWorkerLockWaitExpiryRaceIntegration(t *testing.T) {
	dbEnv := newIsolatedMySQL(t)
	runMigrationsUp(t, dbEnv.DB)

	ctx := context.Background()
	ids := system.UUIDv7Generator{}
	clientID, _ := ids.NewID()
	seedClientForIntegration(t, dbEnv, clientID)

	createSvc := jobs.NewCreateService(
		mysql.NewCreateJobUnitOfWork(dbEnv.DB),
		mysql.NewJobRepository(dbEnv.DB),
		mysql.NewOutboxRepository(dbEnv.DB),
		ids,
		domain.NewCoreMVPRegistry(),
		slog.New(slog.NewJSONHandler(io.Discard, nil)),
		jobs.CreateConfig{DefaultPayloadVersion: 1, DefaultMaxAttempts: 5, MaxOutstandingPerClient: 100, OutstandingHighWater: 1000, OutboxHighWater: 1000},
	)
	created, err := createSvc.Execute(ctx, jobs.CreateJobCommand{
		Principal: domain.AuthPrincipal{ClientID: clientID, Scopes: []string{"jobs:write"}},
		RawBody:   []byte(`{"type":"email.send","payload":{"to":"race@example.com","subject":"Race","template":"welcome"}}`),
	})
	require.NoError(t, err)

	execStore := mysql.NewJobExecutionStore(dbEnv.DB)
	tok, _ := ids.NewID()
	claim, err := execStore.ClaimJob(ctx, created.Job.ID, domain.QueueEmail, 1, "worker-race", tok, 400*time.Millisecond)
	require.NoError(t, err)

	// Tx A acquires row lock while lease is still active.
	txA, err := dbEnv.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	require.NoError(t, err)
	var locked string
	require.NoError(t, txA.QueryRowContext(ctx, `SELECT id FROM jobs WHERE id = ? FOR UPDATE`, created.Job.ID).Scan(&locked))

	// Launch Tx B (FinishCompleted) concurrently while lease is still active.
	bErrCh := make(chan error, 1)
	go func() {
		_, finErr := execStore.FinishCompleted(ctx, created.Job.ID, claim.AttemptNumber, tok, []byte(`{"ok":true}`), claim.StartedAt)
		bErrCh <- finErr
	}()

	// Observe lock wait in performance_schema.data_lock_waits via RootDB.
	lockDeadline := time.Now().Add(5 * time.Second)
	observedWait := false
	for time.Now().Before(lockDeadline) {
		var waits int
		if err := dbEnv.RootDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM performance_schema.data_lock_waits`).Scan(&waits); err == nil && waits > 0 {
			observedWait = true
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	require.True(t, observedWait, "expected FinishCompleted transaction to block on jobs row lock")

	// Wait until MySQL UTC_TIMESTAMP(3) >= lease_expires_at, then release Tx A untouched.
	waitUntilExpired(t, dbEnv.DB, created.Job.ID)
	require.NoError(t, txA.Rollback())

	// Tx B must read post-lock UTC_TIMESTAMP(3) and reject with ErrLostLease.
	require.ErrorIs(t, <-bErrCh, domain.ErrLostLease)
}

// §8.4: Safe-to-ACK invariants for completed job, stale generation, and already-committed retrying job.
func TestWorkerDuplicatePublishAndSafeAckInvariantsIntegration(t *testing.T) {
	dbEnv := newIsolatedMySQL(t)
	runMigrationsUp(t, dbEnv.DB)

	ctx := context.Background()
	ids := system.UUIDv7Generator{}
	clientID, _ := ids.NewID()
	seedClientForIntegration(t, dbEnv, clientID)

	createSvc := jobs.NewCreateService(
		mysql.NewCreateJobUnitOfWork(dbEnv.DB),
		mysql.NewJobRepository(dbEnv.DB),
		mysql.NewOutboxRepository(dbEnv.DB),
		ids,
		domain.NewCoreMVPRegistry(),
		slog.New(slog.NewJSONHandler(io.Discard, nil)),
		jobs.CreateConfig{DefaultPayloadVersion: 1, DefaultMaxAttempts: 5, MaxOutstandingPerClient: 100, OutstandingHighWater: 1000, OutboxHighWater: 1000},
	)
	created, err := createSvc.Execute(ctx, jobs.CreateJobCommand{
		Principal: domain.AuthPrincipal{ClientID: clientID, Scopes: []string{"jobs:write"}},
		RawBody:   []byte(`{"type":"email.send","payload":{"to":"ack@example.com","subject":"Ack","template":"welcome"}}`),
	})
	require.NoError(t, err)

	execStore := mysql.NewJobExecutionStore(dbEnv.DB)
	tok1, _ := ids.NewID()
	claim1, err := execStore.ClaimJob(ctx, created.Job.ID, domain.QueueEmail, 1, "w-1", tok1, 30*time.Second)
	require.NoError(t, err)
	require.Equal(t, ports.ClaimOutcomeClaimed, claim1.Outcome)

	// Duplicate delivery while job is actively processing at same generation -> KeepPending (NOT safe to ACK!).
	tokDup, _ := ids.NewID()
	dupWhileProc, err := execStore.ClaimJob(ctx, created.Job.ID, domain.QueueEmail, 1, "w-2", tokDup, 30*time.Second)
	require.NoError(t, err)
	require.Equal(t, ports.ClaimOutcomeKeepPending, dupWhileProc.Outcome)

	// Finish as retrying at generation 1 with stored scheduled_at.
	finRetry, err := execStore.FinishRetry(ctx, created.Job.ID, 1, tok1, "UPSTREAM_UNAVAILABLE", "503", 10*time.Second, claim1.StartedAt)
	require.NoError(t, err)
	require.NotNil(t, finRetry.NextRunAt)

	// Redelivery of generation 1 on retrying job -> SafeAck without changing scheduled_at or attempts (§8.4).
	tokRetryRedeliv, _ := ids.NewID()
	redeliv, err := execStore.ClaimJob(ctx, created.Job.ID, domain.QueueEmail, 1, "w-3", tokRetryRedeliv, 30*time.Second)
	require.NoError(t, err)
	require.Equal(t, ports.ClaimOutcomeSafeAck, redeliv.Outcome)
	require.Equal(t, "retry_already_scheduled", redeliv.Reason)

	var attempts int
	var sched time.Time
	require.NoError(t, dbEnv.DB.QueryRowContext(ctx, `SELECT attempts, scheduled_at FROM jobs WHERE id = ?`, created.Job.ID).Scan(&attempts, &sched))
	require.Equal(t, 1, attempts)
	require.Equal(t, finRetry.NextRunAt.UTC().Truncate(time.Millisecond), sched.UTC().Truncate(time.Millisecond))

	// Advance generation to 2 (queued) and verify stale generation 1 is SafeAck.
	mustExec(t, dbEnv.DB, `UPDATE jobs SET status = 'queued', enqueue_seq = 2, scheduled_at = NULL WHERE id = ?`, created.Job.ID)
	stale, err := execStore.ClaimJob(ctx, created.Job.ID, domain.QueueEmail, 1, "w-4", "tok-stale", 30*time.Second)
	require.NoError(t, err)
	require.Equal(t, ports.ClaimOutcomeSafeAck, stale.Outcome)
	require.Equal(t, "stale_generation", stale.Reason)

	// Claim generation 2, complete it, and verify duplicate generation 2 is SafeAck (job_terminal).
	tok2, _ := ids.NewID()
	claim2, err := execStore.ClaimJob(ctx, created.Job.ID, domain.QueueEmail, 2, "w-4", tok2, 30*time.Second)
	require.NoError(t, err)
	require.Equal(t, ports.ClaimOutcomeClaimed, claim2.Outcome)
	require.Equal(t, 2, claim2.AttemptNumber)

	_, err = execStore.FinishCompleted(ctx, created.Job.ID, 2, tok2, []byte(`{"done":true}`), claim2.StartedAt)
	require.NoError(t, err)

	term, err := execStore.ClaimJob(ctx, created.Job.ID, domain.QueueEmail, 2, "w-5", "tok-term", 30*time.Second)
	require.NoError(t, err)
	require.Equal(t, ports.ClaimOutcomeSafeAck, term.Outcome)
	require.Equal(t, "job_terminal", term.Reason)
}

func waitUntilExpired(t *testing.T, db *sql.DB, jobID string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var expired int
		err := db.QueryRowContext(context.Background(),
			`SELECT COUNT(*) FROM jobs WHERE id = ? AND lease_expires_at <= UTC_TIMESTAMP(3)`,
			jobID,
		).Scan(&expired)
		require.NoError(t, err)
		if expired == 1 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("job %s lease did not expire within deadline", jobID)
}

type handlerFuncImpl func(ctx context.Context, exec ports.JobExecution) ([]byte, error)

func (fn handlerFuncImpl) Execute(ctx context.Context, exec ports.JobExecution) ([]byte, error) {
	return fn(ctx, exec)
}

// Keep unused imports clean; verify structured JSON log redaction helper if needed.
var _ = json.Valid
var _ = strings.Contains
