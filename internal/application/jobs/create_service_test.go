package jobs_test

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lathief/Antriaga/internal/application/jobs"
	"github.com/lathief/Antriaga/internal/application/ports"
	"github.com/lathief/Antriaga/internal/domain"
	"github.com/lathief/Antriaga/internal/platform/logger"
	"github.com/stretchr/testify/require"
)

type uuidGen struct{}

func (uuidGen) NewID() (string, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return "", err
	}
	return id.String(), nil
}

type fakeCreateStore struct {
	client        domain.Client
	jobsByID      map[string]domain.Job
	outboxByJob   map[string]domain.OutboxEvent
	failOutboxErr error
	globalActive  int
	globalOutbox  int
	clientActive  int
	dbNow         time.Time
}

func newFakeCreateStore(c domain.Client, now time.Time) *fakeCreateStore {
	return &fakeCreateStore{
		client:      c,
		jobsByID:    make(map[string]domain.Job),
		outboxByJob: make(map[string]domain.OutboxEvent),
		dbNow:       now,
	}
}

func (f *fakeCreateStore) WithinTx(ctx context.Context, fn func(context.Context, ports.CreateJobTxRepos) error) error {
	// Snapshot to simulate rollback on error
	origJobs := make(map[string]domain.Job, len(f.jobsByID))
	for k, v := range f.jobsByID {
		origJobs[k] = v
	}
	origOutbox := make(map[string]domain.OutboxEvent, len(f.outboxByJob))
	for k, v := range f.outboxByJob {
		origOutbox[k] = v
	}

	tx := ports.CreateJobTxRepos{
		Clients: fakeClientRepo{f},
		Jobs:    fakeJobRepo{f},
		Outbox:  fakeOutboxRepo{f},
		DBNow:   func(context.Context) (time.Time, error) { return f.dbNow, nil },
	}
	if err := fn(ctx, tx); err != nil {
		f.jobsByID = origJobs
		f.outboxByJob = origOutbox
		return err
	}
	return nil
}

type fakeClientRepo struct{ s *fakeCreateStore }

func (r fakeClientRepo) Create(context.Context, domain.Client) error { return nil }
func (r fakeClientRepo) FindByCode(context.Context, string) (*domain.Client, error) {
	return &r.s.client, nil
}
func (r fakeClientRepo) FindByID(context.Context, string) (*domain.Client, error) {
	return &r.s.client, nil
}
func (r fakeClientRepo) FindByIDForUpdate(context.Context, string) (*domain.Client, error) {
	cp := r.s.client
	return &cp, nil
}
func (r fakeClientRepo) List(context.Context) ([]domain.Client, error)    { return nil, nil }
func (r fakeClientRepo) Disable(context.Context, string, time.Time) error { return nil }

type fakeJobRepo struct{ s *fakeCreateStore }

func (r fakeJobRepo) FindByID(_ context.Context, clientID, jobID string) (*domain.Job, error) {
	j, ok := r.s.jobsByID[jobID]
	if !ok || j.ClientID != clientID {
		return nil, domain.ErrJobNotFound
	}
	return &j, nil
}
func (r fakeJobRepo) FindByIdempotencyKey(_ context.Context, clientID, key string) (*domain.Job, error) {
	for _, j := range r.s.jobsByID {
		if j.ClientID == clientID && j.IdempotencyKey != nil && *j.IdempotencyKey == key {
			cp := j
			return &cp, nil
		}
	}
	return nil, domain.ErrJobNotFound
}
func (r fakeJobRepo) List(context.Context, string, ports.JobFilter) ([]domain.Job, int64, error) {
	return nil, 0, nil
}
func (r fakeJobRepo) CountActiveByClient(context.Context, string, int) (int, error) {
	return r.s.clientActive, nil
}
func (r fakeJobRepo) CountActiveGlobalBounded(context.Context, int) (int, error) {
	return r.s.globalActive, nil
}
func (r fakeJobRepo) Insert(_ context.Context, j domain.Job) error {
	r.s.jobsByID[j.ID] = j
	return nil
}

type fakeOutboxRepo struct{ s *fakeCreateStore }

func (r fakeOutboxRepo) Insert(_ context.Context, e domain.OutboxEvent) error {
	if r.s.failOutboxErr != nil {
		return r.s.failOutboxErr
	}
	r.s.outboxByJob[e.JobID] = e
	return nil
}
func (r fakeOutboxRepo) CountPendingGlobalBounded(context.Context, int) (int, error) {
	return r.s.globalOutbox, nil
}

func TestCreateService_RollbackNoFalseLogAndAdmissionGuards(t *testing.T) {
	now := time.Date(2029, 12, 31, 23, 59, 0, 0, time.UTC)
	client := domain.Client{
		ID:              "client-1",
		Code:            "svc-a",
		Status:          domain.ClientStatusActive,
		AllowedJobTypes: []string{domain.JobTypeEmailSend},
	}
	store := newFakeCreateStore(client, now)

	var logBuf bytes.Buffer
	log := logger.New(logger.Options{
		Service: "antriaga", Component: "api", Environment: "test", Version: "dev", InstanceID: "t1",
		Level: "info", Output: &logBuf,
	})

	svc := jobs.NewCreateService(store, fakeJobRepo{store}, fakeOutboxRepo{store}, uuidGen{}, domain.NewCoreMVPRegistry(), log, jobs.CreateConfig{
		MaxOutstandingPerClient: 10,
		OutstandingHighWater:    20,
		OutboxHighWater:         20,
	})

	principal := domain.AuthPrincipal{ClientID: client.ID, APIKeyID: "key-1", Scopes: []string{domain.ScopeJobsCreate}}
	emailBody := []byte(`{"type":"email.send","payload":{"to":"a@b.com","subject":"Hi","template":"welcome"}}`)

	// 1. Outbox failure rolls back job AND emits NO job.accepted log
	store.failOutboxErr = errors.New("outbox disk full")
	_, err := svc.Execute(context.Background(), jobs.CreateJobCommand{
		Principal: principal, RawBody: emailBody, RequestID: "req-1",
	})
	require.Error(t, err)
	require.Empty(t, store.jobsByID)
	require.NotContains(t, logBuf.String(), logger.EventJobAccepted)
	require.Contains(t, logBuf.String(), logger.EventDBCommitFailed)
	store.failOutboxErr = nil

	// 2. Disallowed job type -> ErrJobTypeNotAllowed (403)
	webhookBody := []byte(`{"type":"webhook.deliver","payload":{"event":"o.paid","reference_id":"1","data":{"ok":true}}}`)
	_, err = svc.Execute(context.Background(), jobs.CreateJobCommand{
		Principal: principal, RawBody: webhookBody, RequestID: "req-2",
	})
	require.ErrorIs(t, err, domain.ErrJobTypeNotAllowed)

	// 3. Past scheduled_at -> ErrInvalidSchedule (422)
	pastSchedBody := []byte(`{"type":"email.send","scheduled_at":"2029-12-31T23:59:00.000Z","payload":{"to":"a@b.com","subject":"Hi","template":"welcome"}}`)
	_, err = svc.Execute(context.Background(), jobs.CreateJobCommand{
		Principal: principal, RawBody: pastSchedBody, RequestID: "req-3",
	})
	require.ErrorIs(t, err, domain.ErrInvalidSchedule)

	// 4. Global backpressure -> ErrSystemBackpressure (503)
	store.globalOutbox = 20
	_, err = svc.Execute(context.Background(), jobs.CreateJobCommand{
		Principal: principal, RawBody: emailBody, RequestID: "req-4",
	})
	require.ErrorIs(t, err, domain.ErrSystemBackpressure)
	store.globalOutbox = 0

	// 5. Client active quota -> ErrClientQueueLimitExceeded (429)
	store.clientActive = 10
	_, err = svc.Execute(context.Background(), jobs.CreateJobCommand{
		Principal: principal, RawBody: emailBody, RequestID: "req-5",
	})
	require.ErrorIs(t, err, domain.ErrClientQueueLimitExceeded)
	store.clientActive = 0

	// 6. Future scheduled job inserts NO outbox
	futureSchedBody := []byte(`{"type":"email.send","scheduled_at":"2030-01-01T00:00:00Z","payload":{"to":"a@b.com","subject":"Hi","template":"welcome"}}`)
	res, err := svc.Execute(context.Background(), jobs.CreateJobCommand{
		Principal: principal, RawBody: futureSchedBody, RequestID: "req-6",
	})
	require.NoError(t, err)
	require.Equal(t, domain.JobStatusScheduled, res.Job.Status)
	require.Empty(t, store.outboxByJob)
}
