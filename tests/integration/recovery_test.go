//go:build integration

package integration

import (
	"context"
	"database/sql"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/lathief/Antriaga/internal/adapters/outbound/mysql"
	"github.com/lathief/Antriaga/internal/adapters/outbound/redisstreams"
	"github.com/lathief/Antriaga/internal/adapters/outbound/system"
	"github.com/lathief/Antriaga/internal/application/ports"
	"github.com/lathief/Antriaga/internal/application/reaper"
	"github.com/lathief/Antriaga/internal/application/reconciler"
	"github.com/lathief/Antriaga/internal/application/scheduler"
	"github.com/lathief/Antriaga/internal/domain"
	"github.com/stretchr/testify/require"
)

func seedTestClientAndJob(t *testing.T, db *sql.DB, jobID, status string, attempts, maxAttempts int, seq int64, scheduledOffset, leaseOffset *time.Duration, leaseToken string) {
	t.Helper()
	clientID := "client-" + jobID
	mustExec(t, db, `
		INSERT INTO clients (id, code, name, status, created_at, updated_at)
		VALUES (?, ?, ?, 'active', UTC_TIMESTAMP(3), UTC_TIMESTAMP(3))
		ON DUPLICATE KEY UPDATE updated_at = VALUES(updated_at)`,
		clientID, clientID, clientID,
	)

	var schedArg any
	if scheduledOffset != nil {
		schedArg = time.Now().UTC().Add(*scheduledOffset)
	}
	var leaseExpArg any
	var leaseOwnerArg any
	var leaseTokenArg any
	if leaseOffset != nil {
		leaseExpArg = time.Now().UTC().Add(*leaseOffset)
		leaseOwnerArg = "worker-1"
		leaseTokenArg = leaseToken
	}

	mustExec(t, db, `
		INSERT INTO jobs (
			id, client_id, queue, type, payload, payload_version,
			status, attempts, max_attempts, enqueue_seq,
			scheduled_at, lease_owner, lease_token, lease_expires_at,
			created_at, updated_at
		) VALUES (
			?, ?, 'email', 'email.send', '{"to":"user@example.com","template":"welcome","subject":"Hi"}', 1,
			?, ?, ?, ?,
			?, ?, ?, ?,
			UTC_TIMESTAMP(3), UTC_TIMESTAMP(3)
		)`,
		jobID, clientID, status, attempts, maxAttempts, seq,
		schedArg, leaseOwnerArg, leaseTokenArg, leaseExpArg,
	)
}

func TestSchedulerReleasesDueScheduledAndRetryingJobs(t *testing.T) {
	env := newIsolatedMySQL(t)
	runMigrationsUp(t, env.DB)

	past := -2 * time.Second
	future := 60 * time.Second
	seedTestClientAndJob(t, env.DB, "job-sched-due", "scheduled", 0, 5, 1, &past, nil, "")
	seedTestClientAndJob(t, env.DB, "job-retry-due", "retrying", 1, 5, 1, &past, nil, "")
	seedTestClientAndJob(t, env.DB, "job-sched-future", "scheduled", 0, 5, 1, &future, nil, "")

	store := mysql.NewMaintenanceStore(env.DB)
	svc := scheduler.NewService(store, system.UUIDv7Generator{}, slog.New(slog.NewJSONHandler(io.Discard, nil)), scheduler.Config{
		PollInterval: time.Second,
		BatchSize:    100,
	})

	released, err := svc.RunOnce(context.Background())
	require.NoError(t, err)
	require.Equal(t, 2, released)

	for _, id := range []string{"job-sched-due", "job-retry-due"} {
		var status string
		var seq int64
		var sched sql.NullTime
		require.NoError(t, env.DB.QueryRow(`SELECT status, enqueue_seq, scheduled_at FROM jobs WHERE id = ?`, id).Scan(&status, &seq, &sched))
		require.Equal(t, "queued", status)
		require.Equal(t, int64(2), seq)
		require.False(t, sched.Valid)

		var outboxCount int
		require.NoError(t, env.DB.QueryRow(`SELECT COUNT(*) FROM outbox_events WHERE job_id = ? AND enqueue_seq = 2 AND status = 'pending'`, id).Scan(&outboxCount))
		require.Equal(t, 1, outboxCount)
	}

	var futureStatus string
	require.NoError(t, env.DB.QueryRow(`SELECT status FROM jobs WHERE id = 'job-sched-future'`).Scan(&futureStatus))
	require.Equal(t, "scheduled", futureStatus)
}

func TestReaperRaceInjectionMatrix(t *testing.T) {
	ctx := context.Background()
	discardLog := slog.New(slog.NewJSONHandler(io.Discard, nil))

	t.Run("case5_expired_lease_rejects_worker_and_reaper_recovers_once", func(t *testing.T) {
		my := newIsolatedMySQL(t)
		runMigrationsUp(t, my.DB)
		rd := newIsolatedRedis(t)
		rc := redisstreams.NewFromClient(rd.Client, rd.Group, rd.StreamPrefix)
		require.NoError(t, rc.EnsureGroup(ctx, "email"))

		expired := -5 * time.Second
		seedTestClientAndJob(t, my.DB, "job-exp-1", "processing", 1, 5, 1, nil, &expired, "tok-1")
		mustExec(t, my.DB, `
			INSERT INTO job_attempts (job_id, attempt_number, worker_id, lease_token, status, started_at, created_at)
			VALUES ('job-exp-1', 1, 'worker-1', 'tok-1', 'processing', DATE_SUB(UTC_TIMESTAMP(3), INTERVAL 10 SECOND), UTC_TIMESTAMP(3))`)

		streamID, err := rc.Publish(ctx, "email", ports.StreamEnvelope{
			EventID: "evt-1", JobID: "job-exp-1", Queue: "email", EnqueueSeq: 1, SchemaVersion: 1,
		})
		require.NoError(t, err)
		_, err = rc.ReadGroup(ctx, "worker-1", []string{"email"}, 1, 0)
		require.NoError(t, err)

		execStore := mysql.NewJobExecutionStore(my.DB)
		startedAt := time.Now().UTC().Add(-10 * time.Second)
		_, hbErr := execStore.Heartbeat(ctx, "job-exp-1", "tok-1", 30*time.Second)
		require.ErrorIs(t, hbErr, domain.ErrLostLease)
		_, err = execStore.FinishCompleted(ctx, "job-exp-1", 1, "tok-1", []byte(`{"ok":true}`), startedAt)
		require.ErrorIs(t, err, domain.ErrLostLease)
		_, err = execStore.FinishRetry(ctx, "job-exp-1", 1, "tok-1", "ERR", "msg", 10*time.Second, startedAt)
		require.ErrorIs(t, err, domain.ErrLostLease)
		_, err = execStore.FinishDead(ctx, "job-exp-1", 1, "tok-1", "ERR", "msg", startedAt)
		require.ErrorIs(t, err, domain.ErrLostLease)

		// Run reaper with minIdle=1ms.
		time.Sleep(15 * time.Millisecond)
		maintStore := mysql.NewMaintenanceStore(my.DB)
		rp := reaper.NewService(maintStore, rc, system.UUIDv7Generator{}, discardLog, nil, reaper.Config{
			ConsumerID: "reaper-1", MinIdle: time.Millisecond, Queues: []string{"email"},
		})
		require.NoError(t, rp.RunOnce(ctx))

		var status string
		var seq int64
		require.NoError(t, my.DB.QueryRow(`SELECT status, enqueue_seq FROM jobs WHERE id = 'job-exp-1'`).Scan(&status, &seq))
		require.Equal(t, "queued", status)
		require.Equal(t, int64(2), seq)

		var attStatus string
		require.NoError(t, my.DB.QueryRow(`SELECT status FROM job_attempts WHERE job_id = 'job-exp-1' AND attempt_number = 1`).Scan(&attStatus))
		require.Equal(t, "lease_expired", attStatus)

		var outboxCount int
		require.NoError(t, my.DB.QueryRow(`SELECT COUNT(*) FROM outbox_events WHERE job_id = 'job-exp-1' AND enqueue_seq = 2`).Scan(&outboxCount))
		require.Equal(t, 1, outboxCount)

		pending, err := rc.PendingEntries(ctx, "email", 0, 10)
		require.NoError(t, err)
		require.Empty(t, pending, "old PEL entry should be ACKed after committed recovery")
		_ = streamID

		// Late worker result still rejected.
		_, err = execStore.FinishCompleted(ctx, "job-exp-1", 1, "tok-1", []byte(`{"ok":true}`), startedAt)
		require.ErrorIs(t, err, domain.ErrLostLease)
	})

	t.Run("case2_concurrent_reapers_emit_at_most_one_generation", func(t *testing.T) {
		my := newIsolatedMySQL(t)
		runMigrationsUp(t, my.DB)
		rd := newIsolatedRedis(t)
		rc := redisstreams.NewFromClient(rd.Client, rd.Group, rd.StreamPrefix)
		require.NoError(t, rc.EnsureGroup(ctx, "email"))

		expired := -5 * time.Second
		seedTestClientAndJob(t, my.DB, "job-conc-1", "processing", 1, 5, 1, nil, &expired, "tok-1")
		mustExec(t, my.DB, `
			INSERT INTO job_attempts (job_id, attempt_number, worker_id, lease_token, status, started_at, created_at)
			VALUES ('job-conc-1', 1, 'worker-1', 'tok-1', 'processing', DATE_SUB(UTC_TIMESTAMP(3), INTERVAL 10 SECOND), UTC_TIMESTAMP(3))`)

		_, err := rc.Publish(ctx, "email", ports.StreamEnvelope{
			EventID: "evt-1", JobID: "job-conc-1", Queue: "email", EnqueueSeq: 1, SchemaVersion: 1,
		})
		require.NoError(t, err)
		_, err = rc.ReadGroup(ctx, "worker-1", []string{"email"}, 1, 0)
		require.NoError(t, err)
		time.Sleep(15 * time.Millisecond)

		maintStore := mysql.NewMaintenanceStore(my.DB)
		r1 := reaper.NewService(maintStore, rc, system.UUIDv7Generator{}, discardLog, nil, reaper.Config{
			ConsumerID: "reaper-1", MinIdle: time.Millisecond, Queues: []string{"email"},
		})
		r2 := reaper.NewService(maintStore, rc, system.UUIDv7Generator{}, discardLog, nil, reaper.Config{
			ConsumerID: "reaper-2", MinIdle: time.Millisecond, Queues: []string{"email"},
		})

		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); _ = r1.RunOnce(ctx) }()
		go func() { defer wg.Done(); _ = r2.RunOnce(ctx) }()
		wg.Wait()

		var seq int64
		require.NoError(t, my.DB.QueryRow(`SELECT enqueue_seq FROM jobs WHERE id = 'job-conc-1'`).Scan(&seq))
		require.Equal(t, int64(2), seq)

		var outboxCount int
		require.NoError(t, my.DB.QueryRow(`SELECT COUNT(*) FROM outbox_events WHERE job_id = 'job-conc-1'`).Scan(&outboxCount))
		require.Equal(t, 1, outboxCount)
	})

	t.Run("case9_lock_wait_expiry_boundary_rejects_heartbeat", func(t *testing.T) {
		my := newIsolatedMySQL(t)
		runMigrationsUp(t, my.DB)

		active := 350 * time.Millisecond
		seedTestClientAndJob(t, my.DB, "job-lock-9", "processing", 1, 5, 1, nil, &active, "tok-9")

		txA, err := my.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
		require.NoError(t, err)
		defer func() { _ = txA.Rollback() }()

		var dummy string
		require.NoError(t, txA.QueryRowContext(ctx, `SELECT id FROM jobs WHERE id = 'job-lock-9' FOR UPDATE`).Scan(&dummy))

		execStore := mysql.NewJobExecutionStore(my.DB)
		hbDone := make(chan error, 1)
		go func() {
			_, hbErr := execStore.Heartbeat(ctx, "job-lock-9", "tok-9", 30*time.Second)
			hbDone <- hbErr
		}()

		// Wait until MySQL reports UTC_TIMESTAMP(3) >= lease_expires_at on an independent connection.
		require.Eventually(t, func() bool {
			var expired int
			err := my.DB.QueryRowContext(ctx, `SELECT CASE WHEN UTC_TIMESTAMP(3) >= lease_expires_at THEN 1 ELSE 0 END FROM jobs WHERE id = 'job-lock-9'`).Scan(&expired)
			return err == nil && expired == 1
		}, 3*time.Second, 25*time.Millisecond)

		require.NoError(t, txA.Rollback())
		err = <-hbDone
		require.ErrorIs(t, err, domain.ErrLostLease)
	})

	t.Run("case10_queued_in_pel_recovered_without_incrementing_attempts", func(t *testing.T) {
		my := newIsolatedMySQL(t)
		runMigrationsUp(t, my.DB)
		rd := newIsolatedRedis(t)
		rc := redisstreams.NewFromClient(rd.Client, rd.Group, rd.StreamPrefix)
		require.NoError(t, rc.EnsureGroup(ctx, "email"))

		seedTestClientAndJob(t, my.DB, "job-q-10", "queued", 0, 5, 1, nil, nil, "")
		_, err := rc.Publish(ctx, "email", ports.StreamEnvelope{
			EventID: "evt-1", JobID: "job-q-10", Queue: "email", EnqueueSeq: 1, SchemaVersion: 1,
		})
		require.NoError(t, err)
		_, err = rc.ReadGroup(ctx, "dead-worker", []string{"email"}, 1, 0)
		require.NoError(t, err)
		time.Sleep(15 * time.Millisecond)

		maintStore := mysql.NewMaintenanceStore(my.DB)
		rp := reaper.NewService(maintStore, rc, system.UUIDv7Generator{}, discardLog, nil, reaper.Config{
			ConsumerID: "reaper-1", MinIdle: time.Millisecond, Queues: []string{"email"},
		})
		require.NoError(t, rp.RunOnce(ctx))

		var status string
		var attempts int
		var seq int64
		require.NoError(t, my.DB.QueryRow(`SELECT status, attempts, enqueue_seq FROM jobs WHERE id = 'job-q-10'`).Scan(&status, &attempts, &seq))
		require.Equal(t, "queued", status)
		require.Equal(t, 0, attempts)
		require.Equal(t, int64(2), seq)

		pending, err := rc.PendingEntries(ctx, "email", 0, 10)
		require.NoError(t, err)
		require.Empty(t, pending)
	})

	t.Run("case11_retrying_xack_failure_acked_by_reaper_without_mutation", func(t *testing.T) {
		my := newIsolatedMySQL(t)
		runMigrationsUp(t, my.DB)
		rd := newIsolatedRedis(t)
		rc := redisstreams.NewFromClient(rd.Client, rd.Group, rd.StreamPrefix)
		require.NoError(t, rc.EnsureGroup(ctx, "email"))

		future := 30 * time.Second
		seedTestClientAndJob(t, my.DB, "job-r-11", "retrying", 1, 5, 1, &future, nil, "")
		_, err := rc.Publish(ctx, "email", ports.StreamEnvelope{
			EventID: "evt-1", JobID: "job-r-11", Queue: "email", EnqueueSeq: 1, SchemaVersion: 1,
		})
		require.NoError(t, err)
		_, err = rc.ReadGroup(ctx, "worker-1", []string{"email"}, 1, 0)
		require.NoError(t, err)
		time.Sleep(15 * time.Millisecond)

		maintStore := mysql.NewMaintenanceStore(my.DB)
		rp := reaper.NewService(maintStore, rc, system.UUIDv7Generator{}, discardLog, nil, reaper.Config{
			ConsumerID: "reaper-1", MinIdle: time.Millisecond, Queues: []string{"email"},
		})
		require.NoError(t, rp.RunOnce(ctx))

		var status string
		var attempts int
		var seq int64
		require.NoError(t, my.DB.QueryRow(`SELECT status, attempts, enqueue_seq FROM jobs WHERE id = 'job-r-11'`).Scan(&status, &attempts, &seq))
		require.Equal(t, "retrying", status)
		require.Equal(t, 1, attempts)
		require.Equal(t, int64(1), seq)

		pending, err := rc.PendingEntries(ctx, "email", 0, 10)
		require.NoError(t, err)
		require.Empty(t, pending)
	})
}

func TestReconcilerAndConcurrentNoGroupRecovery(t *testing.T) {
	ctx := context.Background()
	discardLog := slog.New(slog.NewJSONHandler(io.Discard, nil))

	t.Run("reconciler_healthy_vs_deleted_entry_concurrent", func(t *testing.T) {
		my := newIsolatedMySQL(t)
		runMigrationsUp(t, my.DB)
		rd := newIsolatedRedis(t)
		rc := redisstreams.NewFromClient(rd.Client, rd.Group, rd.StreamPrefix)
		require.NoError(t, rc.EnsureGroup(ctx, "email"))

		seedTestClientAndJob(t, my.DB, "job-rec-ok", "queued", 0, 5, 1, nil, nil, "")
		okStreamID, err := rc.Publish(ctx, "email", ports.StreamEnvelope{
			EventID: "evt-ok", JobID: "job-rec-ok", Queue: "email", EnqueueSeq: 1, SchemaVersion: 1,
		})
		require.NoError(t, err)
		mustExec(t, my.DB, `
			INSERT INTO outbox_events (id, job_id, enqueue_seq, event_type, status, available_at, published_at, published_stream_id, created_at, updated_at)
			VALUES ('ob-ok', 'job-rec-ok', 1, 'job.ready', 'published', UTC_TIMESTAMP(3), UTC_TIMESTAMP(3), ?, UTC_TIMESTAMP(3), UTC_TIMESTAMP(3))`,
			okStreamID,
		)

		seedTestClientAndJob(t, my.DB, "job-rec-lost", "queued", 0, 5, 1, nil, nil, "")
		lostStreamID, err := rc.Publish(ctx, "email", ports.StreamEnvelope{
			EventID: "evt-lost", JobID: "job-rec-lost", Queue: "email", EnqueueSeq: 1, SchemaVersion: 1,
		})
		require.NoError(t, err)
		mustExec(t, my.DB, `
			INSERT INTO outbox_events (id, job_id, enqueue_seq, event_type, status, available_at, published_at, published_stream_id, created_at, updated_at)
			VALUES ('ob-lost', 'job-rec-lost', 1, 'job.ready', 'published', UTC_TIMESTAMP(3), UTC_TIMESTAMP(3), ?, UTC_TIMESTAMP(3), UTC_TIMESTAMP(3))`,
			lostStreamID,
		)
		require.NoError(t, rd.Client.XDel(ctx, rc.StreamKey("email"), lostStreamID).Err())

		maintStore := mysql.NewMaintenanceStore(my.DB)
		rec1 := reconciler.NewService(maintStore, rc, system.UUIDv7Generator{}, discardLog, reconciler.Config{BatchSize: 100})
		rec2 := reconciler.NewService(maintStore, rc, system.UUIDv7Generator{}, discardLog, reconciler.Config{BatchSize: 100})

		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); _, _ = rec1.RunOnce(ctx) }()
		go func() { defer wg.Done(); _, _ = rec2.RunOnce(ctx) }()
		wg.Wait()

		var okSeq, lostSeq int64
		require.NoError(t, my.DB.QueryRow(`SELECT enqueue_seq FROM jobs WHERE id = 'job-rec-ok'`).Scan(&okSeq))
		require.NoError(t, my.DB.QueryRow(`SELECT enqueue_seq FROM jobs WHERE id = 'job-rec-lost'`).Scan(&lostSeq))
		require.Equal(t, int64(1), okSeq)
		require.Equal(t, int64(2), lostSeq)

		var newOutbox int
		require.NoError(t, my.DB.QueryRow(`SELECT COUNT(*) FROM outbox_events WHERE job_id = 'job-rec-lost' AND enqueue_seq = 2 AND status = 'pending'`).Scan(&newOutbox))
		require.Equal(t, 1, newOutbox)
	})

	t.Run("nogroup_concurrent_consumer_recovery", func(t *testing.T) {
		rd := newIsolatedRedis(t)
		rc := redisstreams.NewFromClient(rd.Client, rd.Group, rd.StreamPrefix)
		require.NoError(t, rc.EnsureGroup(ctx, "email"))
		_, err := rc.Publish(ctx, "email", ports.StreamEnvelope{
			EventID: "evt-ng", JobID: "job-ng", Queue: "email", EnqueueSeq: 1, SchemaVersion: 1,
		})
		require.NoError(t, err)
		require.NoError(t, rd.Client.XGroupDestroy(ctx, rc.StreamKey("email"), rd.Group).Err())

		var mu sync.Mutex
		var received int
		var wg sync.WaitGroup
		wg.Add(2)
		for _, consumer := range []string{"c1", "c2"} {
			go func(c string) {
				defer wg.Done()
				msgs, rErr := rc.ReadGroup(ctx, c, []string{"email"}, 10, 50*time.Millisecond)
				require.NoError(t, rErr)
				mu.Lock()
				received += len(msgs)
				mu.Unlock()
			}(consumer)
		}
		wg.Wait()
		require.Equal(t, 1, received)
	})
}
