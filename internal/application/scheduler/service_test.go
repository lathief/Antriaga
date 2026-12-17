package scheduler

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

type stubIDGen struct {
	n int
}

func (g *stubIDGen) NewID() (string, error) {
	g.n++
	return fmt.Sprintf("outbox-%d", g.n), nil
}

type fakeSchedulerStore struct {
	batches [][]ports.ReleasedJob
	calls   int
	err     error
}

func (f *fakeSchedulerStore) ReleaseDueJobs(_ context.Context, _ int, _ func() (string, error)) ([]ports.ReleasedJob, error) {
	if f.err != nil {
		return nil, f.err
	}
	if f.calls >= len(f.batches) {
		return nil, nil
	}
	b := f.batches[f.calls]
	f.calls++
	return b, nil
}

func TestSchedulerRunOnceDrainsBatches(t *testing.T) {
	store := &fakeSchedulerStore{
		batches: [][]ports.ReleasedJob{
			{
				{JobID: "j1", Queue: "email", Type: "email.send", PreviousStatus: domain.JobStatusScheduled, EnqueueSeq: 2, OutboxID: "o1"},
				{JobID: "j2", Queue: "webhook", Type: "webhook.deliver", PreviousStatus: domain.JobStatusRetrying, EnqueueSeq: 3, OutboxID: "o2"},
			},
			{
				{JobID: "j3", Queue: "email", Type: "email.send", PreviousStatus: domain.JobStatusScheduled, EnqueueSeq: 2, OutboxID: "o3"},
			},
		},
	}
	svc := NewService(store, &stubIDGen{}, slog.New(slog.NewJSONHandler(io.Discard, nil)), Config{
		PollInterval: time.Second,
		BatchSize:    2,
	})

	count, err := svc.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if count != 3 || store.calls != 2 {
		t.Fatalf("expected 3 released in 2 batches, got %d in %d", count, store.calls)
	}
}

func TestSchedulerRunOncePropagatesError(t *testing.T) {
	store := &fakeSchedulerStore{err: errors.New("db down")}
	svc := NewService(store, &stubIDGen{}, slog.New(slog.NewJSONHandler(io.Discard, nil)), Config{})
	if _, err := svc.RunOnce(context.Background()); err == nil {
		t.Fatal("expected error, got nil")
	}
}
