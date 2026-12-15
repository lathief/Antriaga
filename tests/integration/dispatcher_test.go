//go:build integration

package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/lathief/Antriaga/internal/adapters/outbound/mysql"
	"github.com/lathief/Antriaga/internal/adapters/outbound/redisstreams"
	"github.com/lathief/Antriaga/internal/adapters/outbound/system"
	"github.com/lathief/Antriaga/internal/application/dispatcher"
	"github.com/lathief/Antriaga/internal/application/jobs"
	"github.com/lathief/Antriaga/internal/application/ports"
	"github.com/lathief/Antriaga/internal/domain"
	"github.com/stretchr/testify/require"
)

func seedClientForIntegration(t *testing.T, dbEnv *mysqlTestEnv, clientID string) {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Millisecond)
	mustExec(t, dbEnv.DB, `
		INSERT INTO clients (id, name, code, status, allowed_job_types, created_at, updated_at)
		VALUES (?, ?, ?, 'active', NULL, ?, ?)
	`, clientID, "Integration Client", "int-"+clientID[:8], now, now)
}

func TestDispatcherPublishAndV1EnvelopeIntegration(t *testing.T) {
	dbEnv := newIsolatedMySQL(t)
	runMigrationsUp(t, dbEnv.DB)
	redisEnv := newIsolatedRedis(t)

	ctx := context.Background()
	ids := system.UUIDv7Generator{}
	clientID, err := ids.NewID()
	require.NoError(t, err)
	seedClientForIntegration(t, dbEnv, clientID)

	createSvc := jobs.NewCreateService(
		mysql.NewCreateJobUnitOfWork(dbEnv.DB),
		mysql.NewJobRepository(dbEnv.DB),
		mysql.NewOutboxRepository(dbEnv.DB),
		ids,
		domain.NewCoreMVPRegistry(),
		slog.New(slog.NewJSONHandler(io.Discard, nil)),
		jobs.CreateConfig{
			DefaultPayloadVersion:   1,
			DefaultMaxAttempts:      5,
			MaxOutstandingPerClient: 100,
			OutstandingHighWater:    1000,
			OutboxHighWater:         1000,
		},
	)

	res, err := createSvc.Execute(ctx, jobs.CreateJobCommand{
		Principal: domain.AuthPrincipal{ClientID: clientID, Scopes: []string{"jobs:write"}},
		RawBody:   []byte(`{"type":"email.send","payload":{"to":"user@example.com","subject":"Hello","template":"welcome"}}`),
	})
	require.NoError(t, err)

	streamClient := redisstreams.NewFromClient(redisEnv.Client, redisEnv.Group, redisEnv.StreamPrefix)
	require.NoError(t, streamClient.EnsureGroups(ctx, []string{domain.QueueEmail}))

	var logBuf bytes.Buffer
	dispSvc := dispatcher.NewService(
		mysql.NewOutboxStore(dbEnv.DB),
		streamClient,
		ids,
		slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug})),
		nil,
		dispatcher.Config{
			Owner:          "disp-int-1",
			LeaseTTL:       30 * time.Second,
			PublishTimeout: 5 * time.Second,
			Queues:         []string{domain.QueueEmail},
		},
	)

	processed, err := dispSvc.DispatchOne(ctx)
	require.NoError(t, err)
	require.True(t, processed)

	// Verify outbox row is published with non-empty stream ID and cleared lease columns.
	var status, streamID string
	var leaseToken *string
	err = dbEnv.DB.QueryRowContext(ctx,
		`SELECT status, published_stream_id, lease_token FROM outbox_events WHERE job_id = ?`,
		res.Job.ID,
	).Scan(&status, &streamID, &leaseToken)
	require.NoError(t, err)
	require.Equal(t, "published", status)
	require.NotEmpty(t, streamID)
	require.Nil(t, leaseToken)

	// Verify consumer receives exact 5-field v1 envelope.
	msgs, err := streamClient.ReadGroup(ctx, "worker-int-1", []string{domain.QueueEmail}, 10, 500*time.Millisecond)
	require.NoError(t, err)
	require.Len(t, msgs, 1)
	require.Equal(t, streamID, msgs[0].StreamID)

	env, err := ports.DecodeStreamEnvelope(domain.QueueEmail, msgs[0].Values)
	require.NoError(t, err)
	require.Equal(t, res.Job.ID, env.JobID)
	require.Equal(t, domain.QueueEmail, env.Queue)
	require.Equal(t, int64(1), env.EnqueueSeq)
	require.Equal(t, 1, env.SchemaVersion)
	require.NotEmpty(t, env.EventID)
}

// Verification matrix: "Dispatcher kehilangan lease" (§9.1)
// A stalls past lease expiry; B claims with a fresh token; A's MarkPublished and MarkRetry both fail with ErrOutboxLeaseLost
// without altering status, published_stream_id, or B's active lease.
func TestDispatcherLeaseExpiryFencingIntegration(t *testing.T) {
	dbEnv := newIsolatedMySQL(t)
	runMigrationsUp(t, dbEnv.DB)

	ctx := context.Background()
	ids := system.UUIDv7Generator{}
	clientID, err := ids.NewID()
	require.NoError(t, err)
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
		RawBody:   []byte(`{"type":"email.send","payload":{"to":"a@example.com","subject":"S","template":"t"}}`),
	})
	require.NoError(t, err)

	store := mysql.NewOutboxStore(dbEnv.DB)

	// Dispatcher A claims with short 120ms lease.
	tokA, _ := ids.NewID()
	claimA, err := store.ClaimNext(ctx, "disp-A", tokA, 120*time.Millisecond)
	require.NoError(t, err)
	require.NotNil(t, claimA)
	require.Equal(t, created.Job.ID, claimA.JobID)
	require.Equal(t, 1, claimA.PublishAttempts)

	// Wait until MySQL UTC_TIMESTAMP(3) passes A's lease_expires_at.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		var expired int
		err := dbEnv.DB.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM outbox_events WHERE id = ? AND lease_expires_at <= UTC_TIMESTAMP(3)`,
			claimA.EventID,
		).Scan(&expired)
		require.NoError(t, err)
		if expired == 1 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}

	// Dispatcher B claims the expired row with a fresh token.
	tokB, _ := ids.NewID()
	claimB, err := store.ClaimNext(ctx, "disp-B", tokB, 30*time.Second)
	require.NoError(t, err)
	require.NotNil(t, claimB)
	require.Equal(t, claimA.EventID, claimB.EventID)
	require.NotEqual(t, claimA.LeaseToken, claimB.LeaseToken)
	require.Equal(t, 2, claimB.PublishAttempts)

	// Stale Dispatcher A attempts MarkPublished and MarkRetry -> both rejected with ErrOutboxLeaseLost.
	require.ErrorIs(t, store.MarkPublished(ctx, claimA.EventID, claimA.LeaseToken, "999-0"), domain.ErrOutboxLeaseLost)
	require.ErrorIs(t, store.MarkRetry(ctx, claimA.EventID, claimA.LeaseToken, 5*time.Second, "REDIS_UNAVAILABLE"), domain.ErrOutboxLeaseLost)

	// Row still belongs to B in publishing state.
	var status, owner, token string
	err = dbEnv.DB.QueryRowContext(ctx,
		`SELECT status, lease_owner, lease_token FROM outbox_events WHERE id = ?`,
		claimA.EventID,
	).Scan(&status, &owner, &token)
	require.NoError(t, err)
	require.Equal(t, "publishing", status)
	require.Equal(t, "disp-B", owner)
	require.Equal(t, tokB, token)

	// B successfully marks published.
	require.NoError(t, store.MarkPublished(ctx, claimB.EventID, claimB.LeaseToken, "1730000000123-0"))

	// Stats observe 0 pending.
	stats, err := store.ObserveStats(ctx)
	require.NoError(t, err)
	require.Equal(t, int64(0), stats.PendingByQueue[domain.QueueEmail])
}

// Verification matrix: "Group redis hilang saat runtime" (§8.3, §29.4)
// Delete consumer group while stream has messages, two concurrent consumers recover NOGROUP from "0"
// without restarting or resetting cursor, handling BUSYGROUP safely, and deliver the message.
func TestRedisRuntimeNoGroupRecoveryIntegration(t *testing.T) {
	redisEnv := newIsolatedRedis(t)
	ctx := context.Background()

	streamClient := redisstreams.NewFromClient(redisEnv.Client, redisEnv.Group, redisEnv.StreamPrefix)
	require.NoError(t, streamClient.EnsureGroups(ctx, []string{domain.QueueEmail}))

	streamID, err := streamClient.Publish(ctx, domain.QueueEmail, ports.StreamEnvelope{
		EventID:       "evt-nogroup-1",
		JobID:         "job-nogroup-1",
		Queue:         domain.QueueEmail,
		EnqueueSeq:    1,
		SchemaVersion: 1,
	})
	require.NoError(t, err)

	// Destroy consumer group at runtime while stream still holds the message.
	_, err = redisEnv.Client.XGroupDestroy(ctx, streamClient.StreamKey(domain.QueueEmail), redisEnv.Group).Result()
	require.NoError(t, err)

	// Two consumers call ReadGroup concurrently: both hit NOGROUP, recreate group from "0" (one gets BUSYGROUP),
	// and together receive the message exactly once via consumer group delivery.
	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		received []ports.StreamMessage
	)
	for _, consumer := range []string{"worker-r1", "worker-r2"} {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			msgs, readErr := streamClient.ReadGroup(ctx, name, []string{domain.QueueEmail}, 5, 300*time.Millisecond)
			require.NoError(t, readErr)
			mu.Lock()
			received = append(received, msgs...)
			mu.Unlock()
		}(consumer)
	}
	wg.Wait()

	require.Len(t, received, 1)
	require.Equal(t, streamID, received[0].StreamID)

	raw, _ := json.Marshal(received[0].Values)
	require.Contains(t, string(raw), "job-nogroup-1")
}
