package reconciler

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/lathief/Antriaga/internal/application/ports"
)

type stubIDGen struct{ n int }

func (g *stubIDGen) NewID() (string, error) {
	g.n++
	return fmt.Sprintf("outbox-%d", g.n), nil
}

type fakeReconcilerStore struct {
	candidates []ports.QueuedOutboxCandidate
	republish  ports.ReconcileResult
	calls      int
}

func (s *fakeReconcilerStore) ListQueuedBatch(context.Context, string, int) ([]ports.QueuedOutboxCandidate, error) {
	return s.candidates, nil
}

func (s *fakeReconcilerStore) RepublishMissingQueued(context.Context, string, int64, string, func() (string, error)) (ports.ReconcileResult, error) {
	s.calls++
	return s.republish, nil
}

type fakeStreamProbe struct {
	msg    ports.StreamMessage
	exists bool
	err    error
}

func (f *fakeStreamProbe) EnsureGroups(context.Context, []string) error { return nil }
func (f *fakeStreamProbe) PendingEntries(context.Context, string, time.Duration, int64) ([]ports.PendingEntry, error) {
	return nil, nil
}
func (f *fakeStreamProbe) ClaimMessage(context.Context, string, string, time.Duration, string) (ports.StreamMessage, bool, error) {
	return ports.StreamMessage{}, false, nil
}
func (f *fakeStreamProbe) ProbeEntry(context.Context, string, string) (ports.StreamMessage, bool, error) {
	return f.msg, f.exists, f.err
}
func (f *fakeStreamProbe) Ack(context.Context, string, string) error { return nil }
func (f *fakeStreamProbe) ListConsumers(context.Context, string) ([]ports.ConsumerInfo, error) {
	return nil, nil
}
func (f *fakeStreamProbe) DeleteConsumer(context.Context, string, string) error { return nil }

func TestReconcilerRepublishesConfirmedMissingEntry(t *testing.T) {
	store := &fakeReconcilerStore{
		candidates: []ports.QueuedOutboxCandidate{
			{JobID: "j1", Queue: "email", Type: "email.send", EnqueueSeq: 1, OutboxFound: true, OutboxStatus: "published", PublishedStreamID: "1-0"},
		},
		republish: ports.ReconcileResult{Outcome: ports.ReconcileOutcomeRepublished, JobID: "j1", Queue: "email", Type: "email.send", NewEnqueueSeq: 2},
	}
	svc := NewService(store, &fakeStreamProbe{exists: false}, &stubIDGen{}, slog.New(slog.NewJSONHandler(io.Discard, nil)), Config{})
	n, err := svc.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if n != 1 || store.calls != 1 {
		t.Fatalf("expected 1 republish, got %d (calls=%d)", n, store.calls)
	}
}

func TestReconcilerSkipsOnRedisErrorAndHealthyBacklog(t *testing.T) {
	store := &fakeReconcilerStore{
		candidates: []ports.QueuedOutboxCandidate{
			{JobID: "j1", Queue: "email", Type: "email.send", EnqueueSeq: 1, OutboxFound: true, OutboxStatus: "published", PublishedStreamID: "1-0"},
		},
	}

	// Redis error must NOT republish.
	svcErr := NewService(store, &fakeStreamProbe{err: errors.New("redis timeout")}, &stubIDGen{}, slog.New(slog.NewJSONHandler(io.Discard, nil)), Config{})
	n, err := svcErr.RunOnce(context.Background())
	if err != nil || n != 0 || store.calls != 0 {
		t.Fatalf("expected 0 republish on redis error, got n=%d calls=%d err=%v", n, store.calls, err)
	}

	// Healthy matching entry must NOT republish.
	vals, _ := (ports.StreamEnvelope{SchemaVersion: 1, EventID: "evt-1", JobID: "j1", Queue: "email", EnqueueSeq: 1}).Encode()
	svcOK := NewService(store, &fakeStreamProbe{exists: true, msg: ports.StreamMessage{Queue: "email", StreamID: "1-0", Values: vals}}, &stubIDGen{}, slog.New(slog.NewJSONHandler(io.Discard, nil)), Config{})
	n, err = svcOK.RunOnce(context.Background())
	if err != nil || n != 0 || store.calls != 0 {
		t.Fatalf("expected 0 republish on healthy entry, got n=%d calls=%d err=%v", n, store.calls, err)
	}
}

func TestReconcilerRepublishesWhenStreamIDReusedByDifferentEvent(t *testing.T) {
	store := &fakeReconcilerStore{
		candidates: []ports.QueuedOutboxCandidate{
			{JobID: "j1", Queue: "email", Type: "email.send", EnqueueSeq: 1, OutboxFound: true, OutboxStatus: "published", PublishedStreamID: "1-0"},
		},
		republish: ports.ReconcileResult{Outcome: ports.ReconcileOutcomeRepublished, JobID: "j1", Queue: "email", Type: "email.send", NewEnqueueSeq: 2},
	}
	vals, _ := (ports.StreamEnvelope{SchemaVersion: 1, EventID: "evt-2", JobID: "other-job", Queue: "email", EnqueueSeq: 1}).Encode()
	svc := NewService(store, &fakeStreamProbe{exists: true, msg: ports.StreamMessage{Queue: "email", StreamID: "1-0", Values: vals}}, &stubIDGen{}, slog.New(slog.NewJSONHandler(io.Discard, nil)), Config{})
	n, err := svc.RunOnce(context.Background())
	if err != nil || n != 1 || store.calls != 1 {
		t.Fatalf("expected 1 republish on ID mismatch, got n=%d calls=%d err=%v", n, store.calls, err)
	}
}
