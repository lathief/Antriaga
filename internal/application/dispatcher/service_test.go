package dispatcher_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/lathief/Antriaga/internal/application/dispatcher"
	"github.com/lathief/Antriaga/internal/application/ports"
	"github.com/lathief/Antriaga/internal/domain"
	"github.com/lathief/Antriaga/internal/platform/logger"
	"github.com/stretchr/testify/require"
)

type fakeOutboxStore struct {
	claim             *ports.OutboxClaim
	claimErr          error
	markPublishedErr  error
	markRetryErr      error
	markedStreamID    string
	markedToken       string
	retryBackoff      time.Duration
	retrySafeErr      string
	markPublishedCall int
	markRetryCall     int
}

func (f *fakeOutboxStore) ClaimNext(_ context.Context, _, leaseToken string, _ time.Duration) (*ports.OutboxClaim, error) {
	if f.claimErr != nil {
		return nil, f.claimErr
	}
	if f.claim == nil {
		return nil, nil
	}
	c := *f.claim
	c.LeaseToken = leaseToken
	return &c, nil
}

func (f *fakeOutboxStore) MarkPublished(_ context.Context, _, leaseToken, streamID string) error {
	f.markPublishedCall++
	f.markedToken = leaseToken
	f.markedStreamID = streamID
	return f.markPublishedErr
}

func (f *fakeOutboxStore) MarkRetry(_ context.Context, _, leaseToken string, backoff time.Duration, safeErr string) error {
	f.markRetryCall++
	f.markedToken = leaseToken
	f.retryBackoff = backoff
	f.retrySafeErr = safeErr
	return f.markRetryErr
}

func (f *fakeOutboxStore) ObserveStats(_ context.Context) (ports.OutboxStats, error) {
	return ports.OutboxStats{PendingByQueue: map[string]int64{}}, nil
}

type fakePublisher struct {
	streamID  string
	err       error
	published []ports.StreamEnvelope
}

func (f *fakePublisher) Publish(_ context.Context, _ string, env ports.StreamEnvelope) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	f.published = append(f.published, env)
	return f.streamID, nil
}

func (f *fakePublisher) StreamLen(_ context.Context, _ string) (int64, error) { return 0, nil }

type seqIDGen struct{ n int }

func (g *seqIDGen) NewID() (string, error) {
	g.n++
	return "tok-1", nil
}

func newTestLogger(buf *bytes.Buffer) *slog.Logger {
	return slog.New(slog.NewJSONHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

func parseEvents(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var m map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &m))
		out = append(out, m)
	}
	return out
}

func TestDispatchOne_SuccessEmitsPublishedAfterCommit(t *testing.T) {
	var buf bytes.Buffer
	store := &fakeOutboxStore{
		claim: &ports.OutboxClaim{EventID: "evt-1", JobID: "job-1", Queue: "email", EnqueueSeq: 1, PublishAttempts: 1},
	}
	pub := &fakePublisher{streamID: "1730000000000-0"}
	svc := dispatcher.NewService(store, pub, &seqIDGen{}, newTestLogger(&buf), nil, dispatcher.Config{
		Owner:          "maint-1",
		LeaseTTL:       30 * time.Second,
		PublishTimeout: 5 * time.Second,
	})

	processed, err := svc.DispatchOne(context.Background())
	require.NoError(t, err)
	require.True(t, processed)
	require.Len(t, pub.published, 1)
	require.Equal(t, 1, store.markPublishedCall)
	require.Equal(t, "1730000000000-0", store.markedStreamID)

	events := parseEvents(t, &buf)
	var sawPublished bool
	for _, e := range events {
		if e["event"] == logger.EventOutboxPublished {
			sawPublished = true
			require.Equal(t, "job-1", e["job_id"])
			require.Equal(t, "1730000000000-0", e["stream_id"])
		}
	}
	require.True(t, sawPublished)
}

func TestDispatchOne_PublishFailureSchedulesBoundedBackoff(t *testing.T) {
	var buf bytes.Buffer
	store := &fakeOutboxStore{
		claim: &ports.OutboxClaim{EventID: "evt-2", JobID: "job-2", Queue: "webhook", EnqueueSeq: 1, PublishAttempts: 3},
	}
	pub := &fakePublisher{err: errors.New("connection refused")}
	svc := dispatcher.NewService(store, pub, &seqIDGen{}, newTestLogger(&buf), nil, dispatcher.Config{
		Owner: "maint-1",
	})

	processed, err := svc.DispatchOne(context.Background())
	require.NoError(t, err)
	require.True(t, processed)
	require.Equal(t, 1, store.markRetryCall)
	require.Equal(t, 4*time.Second, store.retryBackoff) // 1s * 2^(3-1)
	require.Equal(t, "REDIS_UNAVAILABLE", store.retrySafeErr)

	for _, e := range parseEvents(t, &buf) {
		require.NotEqual(t, logger.EventOutboxPublished, e["event"])
	}
}

func TestDispatchOne_LostLeaseLogsLeaseLostWithoutPublished(t *testing.T) {
	var buf bytes.Buffer
	store := &fakeOutboxStore{
		claim:            &ports.OutboxClaim{EventID: "evt-3", JobID: "job-3", Queue: "email", EnqueueSeq: 1, PublishAttempts: 1},
		markPublishedErr: domain.ErrOutboxLeaseLost,
	}
	pub := &fakePublisher{streamID: "1730000000001-0"}
	svc := dispatcher.NewService(store, pub, &seqIDGen{}, newTestLogger(&buf), nil, dispatcher.Config{
		Owner: "maint-1",
	})

	processed, err := svc.DispatchOne(context.Background())
	require.NoError(t, err)
	require.True(t, processed)

	var sawLeaseLost bool
	for _, e := range parseEvents(t, &buf) {
		require.NotEqual(t, logger.EventOutboxPublished, e["event"])
		if e["event"] == logger.EventOutboxLeaseLost {
			sawLeaseLost = true
		}
	}
	require.True(t, sawLeaseLost)
}

func TestDispatchOne_MarkPublishedInfraFailureLogsMarkFailedWithoutPublished(t *testing.T) {
	var buf bytes.Buffer
	store := &fakeOutboxStore{
		claim:            &ports.OutboxClaim{EventID: "evt-4", JobID: "job-4", Queue: "email", EnqueueSeq: 1, PublishAttempts: 1},
		markPublishedErr: errors.New("mysql gone away"),
	}
	pub := &fakePublisher{streamID: "1730000000002-0"}
	svc := dispatcher.NewService(store, pub, &seqIDGen{}, newTestLogger(&buf), nil, dispatcher.Config{
		Owner: "maint-1",
	})

	processed, err := svc.DispatchOne(context.Background())
	require.Error(t, err)
	require.True(t, processed)

	var sawMarkFailed bool
	for _, e := range parseEvents(t, &buf) {
		require.NotEqual(t, logger.EventOutboxPublished, e["event"])
		if e["event"] == logger.EventOutboxMarkFailed {
			sawMarkFailed = true
		}
	}
	require.True(t, sawMarkFailed)
}
