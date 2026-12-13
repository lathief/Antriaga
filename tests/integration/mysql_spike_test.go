//go:build integration

package integration

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/golang-migrate/migrate/v4"
	"github.com/stretchr/testify/require"
)

// TestMySQLSpike_PostLockClockAndLeaseBoundaries is the mandatory Task 4 spike test (§9.2, §29.3 #8 & #9).
// It proves on real MySQL 8.4:
//  1. Exact millisecond boundary at fixed decision time T:
//     T+1ms is active (lease_expires_at > T), whereas T and T-1ms are expired (lease_expires_at <= T).
//  2. Lock-wait expiry race: Tx A holds row lock while lease is still active; Tx B waits on SELECT ... FOR UPDATE;
//     an observer connection waits until UTC_TIMESTAMP(3) >= lease_expires_at, then Tx A releases its lock without
//     mutating status/token. Tx B reads UTC_TIMESTAMP(3) in a SEPARATE statement AFTER lock acquisition and MUST
//     reject the guarded update (0 rows affected -> ErrLostLease).
func TestMySQLSpike_PostLockClockAndLeaseBoundaries(t *testing.T) {
	env := newIsolatedMySQL(t)
	runMigrationsUp(t, env.DB)

	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Millisecond)
	clientID := "019a0000-0000-7000-8000-000000000001"
	mustExec(t, env.DB,
		`INSERT INTO clients (id, code, name, status, created_at, updated_at) VALUES (?, ?, ?, 'active', ?, ?)`,
		clientID, "spike-client", "Spike Client", now, now,
	)

	// Part 1: Exact millisecond boundaries (T+1ms active; T and T-1ms expired).
	t.Run("exact_millisecond_boundaries", func(t *testing.T) {
		decisionT := time.Date(2030, 1, 1, 0, 0, 10, 500_000_000, time.UTC)
		token := "019a0000-0000-7000-8000-aaaaaaaaaaaa"
		cases := []struct {
			name          string
			jobID         string
			expiresAt     time.Time
			expectActive  bool
			expectExpired bool
		}{
			{"T+1ms_active", "019a0000-0000-7000-8000-100000000001", decisionT.Add(time.Millisecond), true, false},
			{"T_exact_expired", "019a0000-0000-7000-8000-100000000002", decisionT, false, true},
			{"T-1ms_expired", "019a0000-0000-7000-8000-100000000003", decisionT.Add(-time.Millisecond), false, true},
		}

		for _, tc := range cases {
			mustExec(t, env.DB,
				`INSERT INTO jobs (id, client_id, queue, type, payload, payload_version, status, attempts, max_attempts, enqueue_seq, lease_owner, lease_token, lease_expires_at, created_at, updated_at)
				 VALUES (?, ?, 'email', 'email.send', '{}', 1, 'processing', 1, 5, 1, 'w1', ?, ?, ?, ?)`,
				tc.jobID, clientID, token, tc.expiresAt, now, now,
			)

			// Worker guard: lease_expires_at > db_now
			var activeMatch int
			err := env.DB.QueryRowContext(ctx,
				`SELECT COUNT(*) FROM jobs WHERE id = ? AND status = 'processing' AND lease_token = ? AND lease_expires_at > ?`,
				tc.jobID, token, decisionT,
			).Scan(&activeMatch)
			require.NoError(t, err)

			// Recovery guard: lease_expires_at <= db_now
			var expiredMatch int
			err = env.DB.QueryRowContext(ctx,
				`SELECT COUNT(*) FROM jobs WHERE id = ? AND status = 'processing' AND lease_token = ? AND lease_expires_at <= ?`,
				tc.jobID, token, decisionT,
			).Scan(&expiredMatch)
			require.NoError(t, err)

			if tc.expectActive {
				require.Equal(t, 1, activeMatch, tc.name)
				require.Equal(t, 0, expiredMatch, tc.name)
			}
			if tc.expectExpired {
				require.Equal(t, 0, activeMatch, tc.name)
				require.Equal(t, 1, expiredMatch, tc.name)
			}
		}
	})

	// Part 2: Lock-wait expiry race (§29.3 #9) using separate SELECT UTC_TIMESTAMP(3) after row lock.
	t.Run("lock_wait_expiry_race_post_lock_clock", func(t *testing.T) {
		jobID := "019a0000-0000-7000-8000-200000000001"
		token := "019a0000-0000-7000-8000-bbbbbbbbbbbb"

		var dbStart time.Time
		require.NoError(t, env.DB.QueryRowContext(ctx, `SELECT UTC_TIMESTAMP(3)`).Scan(&dbStart))
		expiresAt := dbStart.Add(400 * time.Millisecond)

		mustExec(t, env.DB,
			`INSERT INTO jobs (id, client_id, queue, type, payload, payload_version, status, attempts, max_attempts, enqueue_seq, lease_owner, lease_token, lease_expires_at, created_at, updated_at)
			 VALUES (?, ?, 'email', 'email.send', '{}', 1, 'processing', 1, 5, 1, 'w1', ?, ?, ?, ?)`,
			jobID, clientID, token, expiresAt, dbStart, dbStart,
		)

		// Tx A acquires row lock while lease is still active.
		txA, err := env.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
		require.NoError(t, err)
		defer func() { _ = txA.Rollback() }()

		var lockedStatus string
		require.NoError(t, txA.QueryRowContext(ctx, `SELECT status FROM jobs WHERE id = ? FOR UPDATE`, jobID).Scan(&lockedStatus))
		require.Equal(t, "processing", lockedStatus)

		// Start Tx B (simulating worker heartbeat/finalize) which enters lock wait while lease is still active.
		type txBResult struct {
			rowsAffected int64
			postLockNow  time.Time
			err          error
		}
		resCh := make(chan txBResult, 1)
		txBStarted := make(chan struct{})
		go func() {
			txB, err := env.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
			if err != nil {
				resCh <- txBResult{err: err}
				return
			}
			defer func() { _ = txB.Rollback() }()

			close(txBStarted)
			var st string
			if err := txB.QueryRowContext(ctx, `SELECT status FROM jobs WHERE id = ? FOR UPDATE`, jobID).Scan(&st); err != nil {
				resCh <- txBResult{err: err}
				return
			}
			// Sample MySQL UTC_TIMESTAMP(3) in a SEPARATE statement AFTER lock acquisition (§9.2).
			var postLockNow time.Time
			if err := txB.QueryRowContext(ctx, `SELECT UTC_TIMESTAMP(3)`).Scan(&postLockNow); err != nil {
				resCh <- txBResult{err: err}
				return
			}
			res, err := txB.ExecContext(ctx,
				`UPDATE jobs SET status = 'completed', completed_at = ?, updated_at = ?
				 WHERE id = ? AND status = 'processing' AND lease_token = ? AND lease_expires_at > ?`,
				postLockNow, postLockNow, jobID, token, postLockNow,
			)
			if err != nil {
				resCh <- txBResult{err: err}
				return
			}
			affected, _ := res.RowsAffected()
			if affected == 1 {
				_ = txB.Commit()
			}
			resCh <- txBResult{rowsAffected: affected, postLockNow: postLockNow}
		}()

		<-txBStarted
		// Wait until MySQL reports a lock wait in performance_schema.data_lock_waits (observed via RootDB).
		require.Eventually(t, func() bool {
			var waiters int
			if err := env.RootDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM performance_schema.data_lock_waits`).Scan(&waiters); err != nil {
				t.Logf("data_lock_waits query err: %v", err)
				return false
			}
			return waiters > 0
		}, 5*time.Second, 15*time.Millisecond, "Tx B should be observed waiting on row lock")

		// Separate connection observes UTC_TIMESTAMP(3) >= lease_expires_at.
		require.Eventually(t, func() bool {
			var obsNow time.Time
			if err := env.DB.QueryRowContext(ctx, `SELECT UTC_TIMESTAMP(3)`).Scan(&obsNow); err != nil {
				return false
			}
			return !obsNow.Before(expiresAt)
		}, 5*time.Second, 15*time.Millisecond)

		// Release Tx A without mutating status or token.
		require.NoError(t, txA.Rollback())

		res := <-resCh
		require.NoError(t, res.err)
		require.False(t, res.postLockNow.Before(expiresAt), "post-lock db_now must be >= lease_expires_at")
		require.Equal(t, int64(0), res.rowsAffected, "guarded update must reject expired lease after lock wait (ErrLostLease)")

		// Confirm job remains untouched in processing state.
		var finalStatus string
		require.NoError(t, env.DB.QueryRowContext(ctx, `SELECT status FROM jobs WHERE id = ?`, jobID).Scan(&finalStatus))
		require.Equal(t, "processing", finalStatus)
	})
}

// TestMySQLMigrations_SchemaAndConstraints verifies migrations 000001..000005 up/down and key schema invariants.
func TestMySQLMigrations_SchemaAndConstraints(t *testing.T) {
	env := newIsolatedMySQL(t)
	m := runMigrationsUp(t, env.DB)

	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Millisecond)
	clientA := "019a0000-0000-7000-8000-00000000000a"
	clientB := "019a0000-0000-7000-8000-00000000000b"

	mustExec(t, env.DB, `INSERT INTO clients (id, code, name, status, created_at, updated_at) VALUES (?, 'client-a', 'Client A', 'active', ?, ?)`, clientA, now, now)
	mustExec(t, env.DB, `INSERT INTO clients (id, code, name, status, created_at, updated_at) VALUES (?, 'client-b', 'Client B', 'active', ?, ?)`, clientB, now, now)

	// FK violation rejected on jobs
	_, err := env.DB.ExecContext(ctx,
		`INSERT INTO jobs (id, client_id, queue, type, payload, status, created_at, updated_at)
		 VALUES ('019a0000-0000-7000-8000-999999999999', '019a0000-0000-7000-8000-deadbeef0000', 'email', 'email.send', '{}', 'queued', ?, ?)`,
		now, now,
	)
	require.Error(t, err)

	// Same idempotency_key allowed across two different clients; case-sensitive within same client; NULL allowed multiple times
	webhookPayload := `{"event":"order.paid","reference_id":"ORD-1","data":{"big":9007199254740993,"precise":0.123456789012345678901,"dec":1.0}}`
	jobA1 := "019a0000-0000-7000-8000-300000000001"
	jobA2 := "019a0000-0000-7000-8000-300000000002"
	jobA3 := "019a0000-0000-7000-8000-300000000003"
	jobA4 := "019a0000-0000-7000-8000-300000000004"
	jobB1 := "019a0000-0000-7000-8000-300000000005"

	mustExec(t, env.DB, `INSERT INTO jobs (id, client_id, queue, type, payload, status, idempotency_key, created_at, updated_at) VALUES (?, ?, 'webhook', 'webhook.deliver', ?, 'queued', 'Event-A', ?, ?)`, jobA1, clientA, webhookPayload, now, now)
	// Case-sensitive: 'event-a' != 'Event-A'
	mustExec(t, env.DB, `INSERT INTO jobs (id, client_id, queue, type, payload, status, idempotency_key, created_at, updated_at) VALUES (?, ?, 'webhook', 'webhook.deliver', ?, 'queued', 'event-a', ?, ?)`, jobA2, clientA, webhookPayload, now, now)
	// Same key for different client allowed
	mustExec(t, env.DB, `INSERT INTO jobs (id, client_id, queue, type, payload, status, idempotency_key, created_at, updated_at) VALUES (?, ?, 'webhook', 'webhook.deliver', ?, 'queued', 'Event-A', ?, ?)`, jobB1, clientB, webhookPayload, now, now)
	// Duplicate key for same client rejected
	_, err = env.DB.ExecContext(ctx, `INSERT INTO jobs (id, client_id, queue, type, payload, status, idempotency_key, created_at, updated_at) VALUES ('019a0000-0000-7000-8000-300000000099', ?, 'webhook', 'webhook.deliver', '{}', 'queued', 'Event-A', ?, ?)`, clientA, now, now)
	require.True(t, isDuplicateEntryErr(err), "expected duplicate key error, got: %v", err)
	// Multiple NULL keys allowed in same client
	mustExec(t, env.DB, `INSERT INTO jobs (id, client_id, queue, type, payload, status, idempotency_key, created_at, updated_at) VALUES (?, ?, 'email', 'email.send', '{}', 'queued', NULL, ?, ?)`, jobA3, clientA, now, now)
	mustExec(t, env.DB, `INSERT INTO jobs (id, client_id, queue, type, payload, status, idempotency_key, created_at, updated_at) VALUES (?, ?, 'email', 'email.send', '{}', 'queued', NULL, ?, ?)`, jobA4, clientA, now, now)

	// Verify webhook numeric tokens survive verbatim in MEDIUMTEXT utf8mb4_bin
	var storedPayload string
	require.NoError(t, env.DB.QueryRowContext(ctx, `SELECT payload FROM jobs WHERE id = ?`, jobA1).Scan(&storedPayload))
	require.Equal(t, webhookPayload, storedPayload)

	// Outbox unique (job_id, enqueue_seq) enforced
	mustExec(t, env.DB, `INSERT INTO outbox_events (id, job_id, enqueue_seq, status, available_at, created_at, updated_at) VALUES ('019a0000-0000-7000-8000-400000000001', ?, 1, 'pending', ?, ?, ?)`, jobA1, now, now, now)
	_, err = env.DB.ExecContext(ctx, `INSERT INTO outbox_events (id, job_id, enqueue_seq, status, available_at, created_at, updated_at) VALUES ('019a0000-0000-7000-8000-400000000002', ?, 1, 'pending', ?, ?, ?)`, jobA1, now, now, now)
	require.True(t, isDuplicateEntryErr(err), "expected duplicate outbox (job_id, enqueue_seq) error, got: %v", err)

	// Verify full down migration and clean re-up
	require.NoError(t, m.Down())
	err = m.Up()
	if err != nil && !errors.Is(err, migrate.ErrNoChange) {
		require.NoError(t, err)
	}
}
