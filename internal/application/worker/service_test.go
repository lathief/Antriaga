package worker_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lathief/Antriaga/internal/application/ports"
	"github.com/lathief/Antriaga/internal/application/worker"
	"github.com/lathief/Antriaga/internal/domain"
	"github.com/lathief/Antriaga/internal/platform/logger"
	"github.com/stretchr/testify/require"
)

type fakeConsumer struct {
	mu       sync.Mutex
	acked    []string
	ackErr   error
	readFunc func(ctx context.Context, count int64) ([]ports.StreamMessage, error)
}

func (f *fakeConsumer) EnsureGroups(_ context.Context, _ []string) error { return nil }
func (f *fakeConsumer) ReadGroup(ctx context.Context, _ string, _ []string, count int64, _ time.Duration) ([]ports.StreamMessage, error) {
	if f.readFunc != nil {
		return f.readFunc(ctx, count)
	}
	<-ctx.Done()
	return nil, ctx.Err()
}
func (f *fakeConsumer) Ack(_ context.Context, _, streamID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ackErr != nil {
		return f.ackErr
	}
	f.acked = append(f.acked, streamID)
	return nil
}
func (f *fakeConsumer) ackCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.acked)
}

type fakeExecStore struct {
	mu          sync.Mutex
	claimRes    ports.ClaimResult
	claimErr    error
	hbErr       error
	hbCalls     int
	completed   int
	retried     int
	dead        int
	finishErr   error
	lastErrCode string
	lastDelay   time.Duration
}

func (f *fakeExecStore) ClaimJob(_ context.Context, _, _ string, _ int64, _, token string, _ time.Duration) (ports.ClaimResult, error) {
	if f.claimErr != nil {
		return ports.ClaimResult{}, f.claimErr
	}
	r := f.claimRes
	r.LeaseToken = token
	return r, nil
}
func (f *fakeExecStore) Heartbeat(_ context.Context, _, _ string, ttl time.Duration) (time.Time, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hbCalls++
	if f.hbErr != nil {
		return time.Time{}, f.hbErr
	}
	return time.Now().UTC().Add(ttl), nil
}
func (f *fakeExecStore) FinishCompleted(_ context.Context, _ string, _ int, _ string, _ []byte, _ time.Time) (ports.FinishResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.finishErr != nil {
		return ports.FinishResult{}, f.finishErr
	}
	f.completed++
	return ports.FinishResult{FinishedAt: time.Now().UTC(), DurationMS: 12}, nil
}
func (f *fakeExecStore) FinishRetry(_ context.Context, _ string, _ int, _, errCode, _ string, retryDelay time.Duration, _ time.Time) (ports.FinishResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.finishErr != nil {
		return ports.FinishResult{}, f.finishErr
	}
	f.retried++
	f.lastErrCode = errCode
	f.lastDelay = retryDelay
	next := time.Now().UTC().Add(retryDelay)
	return ports.FinishResult{FinishedAt: time.Now().UTC(), DurationMS: 15, NextRunAt: &next}, nil
}
func (f *fakeExecStore) FinishDead(_ context.Context, _ string, _ int, _, errCode, _ string, _ time.Time) (ports.FinishResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.finishErr != nil {
		return ports.FinishResult{}, f.finishErr
	}
	f.dead++
	f.lastErrCode = errCode
	return ports.FinishResult{FinishedAt: time.Now().UTC(), DurationMS: 15}, nil
}

type handlerFunc func(ctx context.Context, exec ports.JobExecution) ([]byte, error)

func (fn handlerFunc) Execute(ctx context.Context, exec ports.JobExecution) ([]byte, error) {
	return fn(ctx, exec)
}

type fixedID struct{}

func (fixedID) NewID() (string, error) { return "lease-tok-1", nil }

func validMsg(queue string) ports.StreamMessage {
	return ports.StreamMessage{
		Queue:    queue,
		StreamID: "1730000000000-0",
		Values: map[string]any{
			"event_id":       "evt-1",
			"job_id":         "job-1",
			"queue":          queue,
			"enqueue_seq":    "1",
			"schema_version": "1",
		},
	}
}

func parseLogLines(t *testing.T, buf *bytes.Buffer) []map[string]any {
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

func hasEvent(events []map[string]any, name string) bool {
	for _, e := range events {
		if e["event"] == name {
			return true
		}
	}
	return false
}

func baseClaim(jobType string, payloadVer uint16, attempt, maxAttempts int) ports.ClaimResult {
	return ports.ClaimResult{
		Outcome:       ports.ClaimOutcomeClaimed,
		AttemptNumber: attempt,
		StartedAt:     time.Now().UTC(),
		Job: domain.Job{
			ID:             "job-1",
			ClientID:       "client-1",
			Queue:          domain.QueueEmail,
			Type:           jobType,
			Payload:        `{"to":"a@example.com","subject":"Hi","template":"welcome"}`,
			PayloadVersion: payloadVer,
			Status:         domain.JobStatusProcessing,
			Attempts:       attempt,
			MaxAttempts:    maxAttempts,
			EnqueueSeq:     1,
		},
	}
}

func newTestWorker(buf *bytes.Buffer, consumer ports.StreamConsumer, store ports.JobExecutionStore, reg *worker.HandlerRegistry) *worker.Service {
	return worker.NewService(
		consumer,
		store,
		reg,
		fixedID{},
		slog.New(slog.NewJSONHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug})),
		nil,
		worker.Config{
			WorkerID:          "w-test-1",
			Queues:            []string{domain.QueueEmail},
			Concurrency:       2,
			ConsumeBatchMax:   2,
			LeaseTTL:          1 * time.Second,
			HeartbeatInterval: 200 * time.Millisecond,
			ExecutionTimeout:  2 * time.Second,
			ShutdownGrace:     500 * time.Millisecond,
			RetryPolicy: domain.RetryPolicy{
				BaseDelay:     5 * time.Second,
				MaxDelay:      1 * time.Minute,
				JitterPercent: 0,
			},
		},
	)
}

func TestWorker_Retryable503SchedulesRetryAndAcks(t *testing.T) {
	var buf bytes.Buffer
	consumer := &fakeConsumer{}
	store := &fakeExecStore{claimRes: baseClaim(domain.JobTypeEmailSend, 1, 1, 5)}
	reg := worker.NewHandlerRegistry()
	reg.Register(domain.JobTypeEmailSend, 1, handlerFunc(func(_ context.Context, _ ports.JobExecution) ([]byte, error) {
		return nil, &domain.ExecutionError{Code: "UPSTREAM_UNAVAILABLE", Retryable: true, SafeReason: "upstream 503"}
	}))

	svc := newTestWorker(&buf, consumer, store, reg)
	svc.ProcessMessage(context.Background(), validMsg(domain.QueueEmail))

	require.Equal(t, 1, store.retried)
	require.Equal(t, 5*time.Second, store.lastDelay)
	require.Equal(t, 1, consumer.ackCount())

	events := parseLogLines(t, &buf)
	require.True(t, hasEvent(events, logger.EventJobAttemptFailed))
	require.True(t, hasEvent(events, logger.EventJobRetryScheduled))
	require.False(t, hasEvent(events, logger.EventJobDead))
}

func TestWorker_PermanentErrorMovesDirectlyToDead(t *testing.T) {
	var buf bytes.Buffer
	consumer := &fakeConsumer{}
	store := &fakeExecStore{claimRes: baseClaim(domain.JobTypeEmailSend, 1, 1, 5)}
	reg := worker.NewHandlerRegistry()
	reg.Register(domain.JobTypeEmailSend, 1, handlerFunc(func(_ context.Context, _ ports.JobExecution) ([]byte, error) {
		return nil, &domain.ExecutionError{Code: "INVALID_EMAIL", Retryable: false, SafeReason: "upstream rejected 400"}
	}))

	svc := newTestWorker(&buf, consumer, store, reg)
	svc.ProcessMessage(context.Background(), validMsg(domain.QueueEmail))

	require.Equal(t, 1, store.dead)
	require.Equal(t, 0, store.retried)
	require.Equal(t, 1, consumer.ackCount())

	events := parseLogLines(t, &buf)
	require.True(t, hasEvent(events, logger.EventJobDead))
	require.False(t, hasEvent(events, logger.EventJobRetryScheduled))
}

func TestWorker_PanicRecoverySchedulesBoundedRetry(t *testing.T) {
	var buf bytes.Buffer
	consumer := &fakeConsumer{}
	store := &fakeExecStore{claimRes: baseClaim(domain.JobTypeEmailSend, 1, 1, 5)}
	reg := worker.NewHandlerRegistry()
	reg.Register(domain.JobTypeEmailSend, 1, handlerFunc(func(_ context.Context, _ ports.JobExecution) ([]byte, error) {
		panic("boom")
	}))

	svc := newTestWorker(&buf, consumer, store, reg)
	svc.ProcessMessage(context.Background(), validMsg(domain.QueueEmail))

	require.Equal(t, 1, store.retried)
	require.Equal(t, "HANDLER_PANIC", store.lastErrCode)
	require.Equal(t, 1, consumer.ackCount())

	events := parseLogLines(t, &buf)
	require.True(t, hasEvent(events, logger.EventWorkerHandlerPanic))
	require.True(t, hasEvent(events, logger.EventJobRetryScheduled))
	require.False(t, hasEvent(events, logger.EventJobCompleted))
}

func TestWorker_DBCommitFailureDoesNotAckOrLogCompleted(t *testing.T) {
	var buf bytes.Buffer
	consumer := &fakeConsumer{}
	store := &fakeExecStore{
		claimRes:  baseClaim(domain.JobTypeEmailSend, 1, 1, 5),
		finishErr: errors.New("mysql commit failed"),
	}
	reg := worker.NewHandlerRegistry()
	reg.Register(domain.JobTypeEmailSend, 1, handlerFunc(func(_ context.Context, _ ports.JobExecution) ([]byte, error) {
		return []byte(`{"ok":true}`), nil
	}))

	svc := newTestWorker(&buf, consumer, store, reg)
	svc.ProcessMessage(context.Background(), validMsg(domain.QueueEmail))

	require.Equal(t, 0, consumer.ackCount())
	events := parseLogLines(t, &buf)
	require.True(t, hasEvent(events, logger.EventDBCommitFailed))
	require.False(t, hasEvent(events, logger.EventJobCompleted))
}

func TestWorker_AckFailureAfterCompletedStillLogsCompletedAndAckFailed(t *testing.T) {
	var buf bytes.Buffer
	consumer := &fakeConsumer{ackErr: errors.New("redis down")}
	store := &fakeExecStore{claimRes: baseClaim(domain.JobTypeEmailSend, 1, 1, 5)}
	reg := worker.NewHandlerRegistry()
	reg.Register(domain.JobTypeEmailSend, 1, handlerFunc(func(_ context.Context, _ ports.JobExecution) ([]byte, error) {
		return []byte(`{"ok":true}`), nil
	}))

	svc := newTestWorker(&buf, consumer, store, reg)
	svc.ProcessMessage(context.Background(), validMsg(domain.QueueEmail))

	require.Equal(t, 1, store.completed)
	events := parseLogLines(t, &buf)
	require.True(t, hasEvent(events, logger.EventJobCompleted))
	require.True(t, hasEvent(events, logger.EventRedisAckFailed))
}

func TestWorker_LostLeaseOnFinalizeEmitsLeaseLostWithoutAckOrTransition(t *testing.T) {
	var buf bytes.Buffer
	consumer := &fakeConsumer{}
	store := &fakeExecStore{
		claimRes:  baseClaim(domain.JobTypeEmailSend, 1, 1, 5),
		finishErr: domain.ErrLostLease,
	}
	reg := worker.NewHandlerRegistry()
	reg.Register(domain.JobTypeEmailSend, 1, handlerFunc(func(_ context.Context, _ ports.JobExecution) ([]byte, error) {
		return []byte(`{"ok":true}`), nil
	}))

	svc := newTestWorker(&buf, consumer, store, reg)
	svc.ProcessMessage(context.Background(), validMsg(domain.QueueEmail))

	require.Equal(t, 0, consumer.ackCount())
	events := parseLogLines(t, &buf)
	require.True(t, hasEvent(events, logger.EventWorkerLeaseLost))
	require.False(t, hasEvent(events, logger.EventJobCompleted))
}

func TestWorker_LostLeaseOnHeartbeatCancelsHandlerAndSkipsFinalizeAndAck(t *testing.T) {
	var buf bytes.Buffer
	consumer := &fakeConsumer{}
	store := &fakeExecStore{
		claimRes: baseClaim(domain.JobTypeEmailSend, 1, 1, 5),
		hbErr:    domain.ErrLostLease,
	}
	reg := worker.NewHandlerRegistry()
	handlerCancelled := false
	reg.Register(domain.JobTypeEmailSend, 1, handlerFunc(func(ctx context.Context, _ ports.JobExecution) ([]byte, error) {
		<-ctx.Done()
		handlerCancelled = true
		return nil, ctx.Err()
	}))

	svc := worker.NewService(
		consumer, store, reg, fixedID{},
		slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})),
		nil,
		worker.Config{
			WorkerID:          "w-hb",
			Queues:            []string{domain.QueueEmail},
			Concurrency:       1,
			LeaseTTL:          500 * time.Millisecond,
			HeartbeatInterval: 30 * time.Millisecond,
			ExecutionTimeout:  2 * time.Second,
		},
	)
	svc.ProcessMessage(context.Background(), validMsg(domain.QueueEmail))

	require.True(t, handlerCancelled)
	require.Equal(t, 0, store.completed)
	require.Equal(t, 0, store.retried)
	require.Equal(t, 0, store.dead)
	require.Equal(t, 0, consumer.ackCount())
	events := parseLogLines(t, &buf)
	require.True(t, hasEvent(events, logger.EventWorkerLeaseLost))
}

func TestWorker_UnsupportedPayloadVersionIsBoundedRetryable(t *testing.T) {
	var buf bytes.Buffer
	consumer := &fakeConsumer{}
	// Job has payload_version=2, worker only registers v1 (§30).
	store := &fakeExecStore{claimRes: baseClaim(domain.JobTypeEmailSend, 2, 1, 5)}
	reg := worker.NewHandlerRegistry()
	reg.Register(domain.JobTypeEmailSend, 1, handlerFunc(func(_ context.Context, _ ports.JobExecution) ([]byte, error) {
		return []byte(`{}`), nil
	}))

	svc := newTestWorker(&buf, consumer, store, reg)
	svc.ProcessMessage(context.Background(), validMsg(domain.QueueEmail))

	require.Equal(t, 1, store.retried)
	require.Equal(t, 0, store.dead)
	require.Equal(t, "UNSUPPORTED_PAYLOAD_VERSION_ON_WORKER", store.lastErrCode)
	require.Equal(t, 1, consumer.ackCount())
}

func TestWorker_InvalidEnvelopeLeavesPendingWithoutClaimOrAck(t *testing.T) {
	var buf bytes.Buffer
	consumer := &fakeConsumer{}
	store := &fakeExecStore{}
	reg := worker.NewHandlerRegistry()

	svc := newTestWorker(&buf, consumer, store, reg)
	svc.ProcessMessage(context.Background(), ports.StreamMessage{
		Queue:    domain.QueueEmail,
		StreamID: "1730000000009-0",
		Values:   map[string]any{"job_id": "job-1", "schema_version": "99"},
	})

	require.Equal(t, 0, consumer.ackCount())
	events := parseLogLines(t, &buf)
	require.True(t, hasEvent(events, logger.EventRedisEnvelopeInvalid))
	require.False(t, hasEvent(events, logger.EventJobClaimed))
}

func TestWorker_BoundedConcurrencyNeverOverPrefetches(t *testing.T) {
	var buf bytes.Buffer
	block := make(chan struct{})
	var (
		mu             sync.Mutex
		observedCounts []int64
		delivered      bool
	)
	consumer := &fakeConsumer{
		readFunc: func(ctx context.Context, count int64) ([]ports.StreamMessage, error) {
			mu.Lock()
			observedCounts = append(observedCounts, count)
			already := delivered
			delivered = true
			mu.Unlock()
			if !already {
				return []ports.StreamMessage{validMsg(domain.QueueEmail), validMsg(domain.QueueEmail)}, nil
			}
			<-ctx.Done()
			return nil, ctx.Err()
		},
	}
	store := &fakeExecStore{claimRes: baseClaim(domain.JobTypeEmailSend, 1, 1, 5)}
	reg := worker.NewHandlerRegistry()
	reg.Register(domain.JobTypeEmailSend, 1, handlerFunc(func(_ context.Context, _ ports.JobExecution) ([]byte, error) {
		<-block
		return []byte(`{"ok":true}`), nil
	}))

	svc := newTestWorker(&buf, consumer, store, reg)
	runCtx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- svc.Run(runCtx)
	}()

	// Wait briefly while both slots are occupied; ReadGroup must NOT be called a second time while 0 slots are free.
	time.Sleep(80 * time.Millisecond)
	mu.Lock()
	require.Equal(t, []int64{2}, observedCounts)
	mu.Unlock()

	close(block)
	time.Sleep(50 * time.Millisecond)
	cancel()
	require.NoError(t, <-done)

	events := parseLogLines(t, &buf)
	require.True(t, hasEvent(events, logger.EventComponentStopped))
}
