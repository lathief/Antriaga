package reaper

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/lathief/Antriaga/internal/application/ports"
	"github.com/lathief/Antriaga/internal/domain"
)

type stubIDGen struct{ n int }

func (g *stubIDGen) NewID() (string, error) {
	g.n++
	return fmt.Sprintf("id-%d", g.n), nil
}

type fakeMetrics struct {
	undecodable map[string]int
}

func (m *fakeMetrics) IncPELUndecodable(queue string) {
	if m.undecodable == nil {
		m.undecodable = make(map[string]int)
	}
	m.undecodable[queue]++
}

type fakeReaperStore struct {
	insp    ports.ReaperInspection
	inspErr error
	res     ports.ReaperRecoverResult
	recErr  error

	inspectCalls int
	recoverCalls int
}

func (s *fakeReaperStore) InspectForReaper(context.Context, string, int64) (ports.ReaperInspection, error) {
	s.inspectCalls++
	return s.insp, s.inspErr
}

func (s *fakeReaperStore) RecoverClaimedMessage(context.Context, string, int64, func() (string, error)) (ports.ReaperRecoverResult, error) {
	s.recoverCalls++
	return s.res, s.recErr
}

type fakeStreamMaint struct {
	pending   []ports.PendingEntry
	probeMsg  ports.StreamMessage
	probeOK   bool
	probeErr  error
	claimOK   bool
	claimErr  error
	ackErr    error
	consumers []ports.ConsumerInfo

	claimCalls int
	acked      []string
	deleted    []string
}

func (f *fakeStreamMaint) EnsureGroups(context.Context, []string) error { return nil }
func (f *fakeStreamMaint) PendingEntries(context.Context, string, time.Duration, int64) ([]ports.PendingEntry, error) {
	return f.pending, nil
}
func (f *fakeStreamMaint) ClaimMessage(context.Context, string, string, time.Duration, string) (ports.StreamMessage, bool, error) {
	f.claimCalls++
	return f.probeMsg, f.claimOK, f.claimErr
}
func (f *fakeStreamMaint) ProbeEntry(context.Context, string, string) (ports.StreamMessage, bool, error) {
	return f.probeMsg, f.probeOK, f.probeErr
}
func (f *fakeStreamMaint) Ack(_ context.Context, _ string, streamID string) error {
	if f.ackErr != nil {
		return f.ackErr
	}
	f.acked = append(f.acked, streamID)
	return nil
}
func (f *fakeStreamMaint) ListConsumers(context.Context, string) ([]ports.ConsumerInfo, error) {
	return f.consumers, nil
}
func (f *fakeStreamMaint) DeleteConsumer(_ context.Context, _ string, consumer string) error {
	f.deleted = append(f.deleted, consumer)
	return nil
}

func validMsg(jobID string, seq int64) ports.StreamMessage {
	vals, _ := (ports.StreamEnvelope{
		SchemaVersion: 1,
		EventID:       "evt-1",
		JobID:         jobID,
		Queue:         "email",
		EnqueueSeq:    seq,
	}).Encode()
	return ports.StreamMessage{Queue: "email", StreamID: "1-0", Values: vals}
}

func TestReaperSkipsActiveLeaseWithoutClaimOrAck(t *testing.T) {
	store := &fakeReaperStore{
		insp: ports.ReaperInspection{
			Found:       true,
			Status:      domain.JobStatusProcessing,
			EnqueueSeq:  1,
			LeaseActive: true,
		},
	}
	stream := &fakeStreamMaint{
		pending:  []ports.PendingEntry{{StreamID: "1-0", Consumer: "w1", Idle: 3 * time.Minute}},
		probeMsg: validMsg("job-1", 1),
		probeOK:  true,
	}
	svc := NewService(store, stream, &stubIDGen{}, slog.New(slog.NewJSONHandler(io.Discard, nil)), &fakeMetrics{}, Config{
		ConsumerID: "reaper-1",
		MinIdle:    2 * time.Minute,
		Queues:     []string{"email"},
	})

	if err := svc.RunOnce(context.Background()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if stream.claimCalls != 0 || len(stream.acked) != 0 || store.recoverCalls != 0 {
		t.Fatalf("expected no claim/ack/recover for active lease, got claim=%d ack=%v recover=%d",
			stream.claimCalls, stream.acked, store.recoverCalls)
	}
}

func TestReaperAcksRetryingSameGenWithoutClaim(t *testing.T) {
	store := &fakeReaperStore{
		insp: ports.ReaperInspection{
			Found:       true,
			Status:      domain.JobStatusRetrying,
			EnqueueSeq:  1,
			HasSchedule: true,
		},
	}
	stream := &fakeStreamMaint{
		pending:  []ports.PendingEntry{{StreamID: "1-0", Consumer: "w1", Idle: 3 * time.Minute}},
		probeMsg: validMsg("job-1", 1),
		probeOK:  true,
	}
	svc := NewService(store, stream, &stubIDGen{}, slog.New(slog.NewJSONHandler(io.Discard, nil)), &fakeMetrics{}, Config{
		ConsumerID: "reaper-1",
		MinIdle:    2 * time.Minute,
		Queues:     []string{"email"},
	})

	if err := svc.RunOnce(context.Background()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if stream.claimCalls != 0 || len(stream.acked) != 1 || stream.acked[0] != "1-0" {
		t.Fatalf("expected preflight ACK without claim, got claim=%d ack=%v", stream.claimCalls, stream.acked)
	}
}

func TestReaperDoesNotAckOnDBFailureAfterClaim(t *testing.T) {
	store := &fakeReaperStore{
		insp: ports.ReaperInspection{
			Found:       true,
			Status:      domain.JobStatusProcessing,
			EnqueueSeq:  1,
			LeaseActive: false,
		},
		recErr: errors.New("mysql commit failed"),
	}
	stream := &fakeStreamMaint{
		pending:  []ports.PendingEntry{{StreamID: "1-0", Consumer: "w1", Idle: 3 * time.Minute}},
		probeMsg: validMsg("job-1", 1),
		probeOK:  true,
		claimOK:  true,
	}
	svc := NewService(store, stream, &stubIDGen{}, slog.New(slog.NewJSONHandler(io.Discard, nil)), &fakeMetrics{}, Config{
		ConsumerID: "reaper-1",
		MinIdle:    2 * time.Minute,
		Queues:     []string{"email"},
	})

	if err := svc.RunOnce(context.Background()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if stream.claimCalls != 1 || store.recoverCalls != 1 || len(stream.acked) != 0 {
		t.Fatalf("expected claim=1 recover=1 ack=0, got claim=%d recover=%d ack=%v",
			stream.claimCalls, store.recoverCalls, stream.acked)
	}
}

func TestReaperPreservesWorkerWhenPostClaimRecheckFindsActiveLease(t *testing.T) {
	store := &fakeReaperStore{
		insp: ports.ReaperInspection{
			Found:       true,
			Status:      domain.JobStatusProcessing,
			EnqueueSeq:  1,
			LeaseActive: false,
		},
		res: ports.ReaperRecoverResult{Outcome: ports.ReaperOutcomePreserveWorker},
	}
	stream := &fakeStreamMaint{
		pending:  []ports.PendingEntry{{StreamID: "1-0", Consumer: "w1", Idle: 3 * time.Minute}},
		probeMsg: validMsg("job-1", 1),
		probeOK:  true,
		claimOK:  true,
	}
	svc := NewService(store, stream, &stubIDGen{}, slog.New(slog.NewJSONHandler(io.Discard, nil)), &fakeMetrics{}, Config{
		ConsumerID: "reaper-1",
		MinIdle:    2 * time.Minute,
		Queues:     []string{"email"},
	})

	if err := svc.RunOnce(context.Background()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(stream.acked) != 0 {
		t.Fatalf("must not ACK when preserving active worker, got ack=%v", stream.acked)
	}
}

func TestReaperUndecodableLeavesInPELWithMetricAndBackoff(t *testing.T) {
	m := &fakeMetrics{}
	stream := &fakeStreamMaint{
		pending:  []ports.PendingEntry{{StreamID: "9-0", Consumer: "w1", Idle: 3 * time.Minute}},
		probeMsg: ports.StreamMessage{Queue: "email", StreamID: "9-0", Values: map[string]any{"bad": "data"}},
		probeOK:  true,
	}
	svc := NewService(&fakeReaperStore{}, stream, &stubIDGen{}, slog.New(slog.NewJSONHandler(io.Discard, nil)), m, Config{
		ConsumerID: "reaper-1",
		MinIdle:    2 * time.Minute,
		Queues:     []string{"email"},
	})

	now := time.Unix(1000, 0)
	svc.nowFunc = func() time.Time { return now }

	if err := svc.RunOnce(context.Background()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if m.undecodable["email"] != 1 || len(stream.acked) != 0 {
		t.Fatalf("expected undecodable=1 and ack=0, got %v ack=%v", m.undecodable, stream.acked)
	}
	// Immediate second scan should be backed off.
	if err := svc.RunOnce(context.Background()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if m.undecodable["email"] != 1 {
		t.Fatalf("expected backoff to skip immediate re-probe, got count=%d", m.undecodable["email"])
	}
}

func TestReaperCleansIdleZeroPendingConsumers(t *testing.T) {
	stream := &fakeStreamMaint{
		consumers: []ports.ConsumerInfo{
			{Name: "dead-worker", Pending: 0, Idle: 45 * time.Minute},
			{Name: "busy-worker", Pending: 1, Idle: 45 * time.Minute},
			{Name: "reaper-1", Pending: 0, Idle: 45 * time.Minute},
		},
	}
	svc := NewService(&fakeReaperStore{}, stream, &stubIDGen{}, slog.New(slog.NewJSONHandler(io.Discard, nil)), &fakeMetrics{}, Config{
		ConsumerID:   "reaper-1",
		MinIdle:      2 * time.Minute,
		ConsumerIdle: 30 * time.Minute,
		Queues:       []string{"email"},
	})

	if err := svc.RunOnce(context.Background()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(stream.deleted) != 1 || stream.deleted[0] != "dead-worker" {
		t.Fatalf("expected only dead-worker deleted, got %v", stream.deleted)
	}
}
