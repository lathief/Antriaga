package httpadapter_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	httpadapter "github.com/lathief/Antriaga/internal/adapters/inbound/http"
	"github.com/lathief/Antriaga/internal/adapters/inbound/http/dto"
	"github.com/lathief/Antriaga/internal/adapters/inbound/http/handlers"
	"github.com/lathief/Antriaga/internal/adapters/inbound/http/middleware"
	"github.com/lathief/Antriaga/internal/application/jobs"
	"github.com/lathief/Antriaga/internal/domain"
	"github.com/lathief/Antriaga/internal/platform/config"
	"github.com/lathief/Antriaga/internal/platform/logger"
	"github.com/lathief/Antriaga/internal/platform/metrics"
	"github.com/stretchr/testify/require"
)

type fakeAuth struct {
	principal domain.AuthPrincipal
	err       error
}

func (f fakeAuth) Authenticate(context.Context, string) (domain.AuthPrincipal, error) {
	if f.err != nil {
		return domain.AuthPrincipal{}, f.err
	}
	return f.principal, nil
}

type fakeJobCreator struct {
	result jobs.CreateJobResult
	err    error
}

func (f *fakeJobCreator) Execute(context.Context, jobs.CreateJobCommand) (jobs.CreateJobResult, error) {
	if f.err != nil {
		return jobs.CreateJobResult{}, f.err
	}
	return f.result, nil
}

type fakeJobQuerier struct {
	job      domain.Job
	listRes  jobs.ListJobsResult
	attempts []domain.Attempt
	err      error
}

func (f *fakeJobQuerier) GetJob(context.Context, domain.AuthPrincipal, string) (domain.Job, error) {
	if f.err != nil {
		return domain.Job{}, f.err
	}
	return f.job, nil
}

func (f *fakeJobQuerier) ListJobs(context.Context, domain.AuthPrincipal, jobs.ListJobsQuery) (jobs.ListJobsResult, error) {
	if f.err != nil {
		return jobs.ListJobsResult{}, f.err
	}
	return f.listRes, nil
}

func (f *fakeJobQuerier) GetJobAttempts(context.Context, domain.AuthPrincipal, string) ([]domain.Attempt, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.attempts, nil
}

func newTestLogger(buf *bytes.Buffer) *bytes.Buffer {
	return buf
}

func TestHealthLive_ReturnsOKAndCorrelatesRequestID(t *testing.T) {
	var buf bytes.Buffer
	log := logger.New(logger.Options{
		Service: "antriaga", Component: "api", Environment: "test", Version: "dev", InstanceID: "test-1",
		Level: "info", Output: newTestLogger(&buf),
	})

	cfg := config.APIConfig{AppName: "antriaga", JobMaxPayloadBytes: 262144, LogAccessHealthcheck: true}
	app := httpadapter.NewRouter(cfg, log, httpadapter.RouterDeps{})

	req := httptest.NewRequest(http.MethodGet, "/health/live", nil)
	req.Header.Set(middleware.HeaderRequestID, "req-caller-123")
	resp, err := app.Test(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()

	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Equal(t, "req-caller-123", resp.Header.Get(middleware.HeaderRequestID))

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	var payload dto.HealthLiveResponse
	require.NoError(t, json.Unmarshal(body, &payload))
	require.Equal(t, "ok", payload.Status)

	var logRec map[string]any
	require.NoError(t, json.Unmarshal(buf.Bytes(), &logRec))
	require.Equal(t, logger.EventHTTPRequestCompleted, logRec["event"])
	require.Equal(t, "req-caller-123", logRec["request_id"])
}

func TestHealthReady_DegradedAndUnavailableStates(t *testing.T) {
	var buf bytes.Buffer
	log := logger.New(logger.Options{
		Service: "antriaga", Component: "api", Environment: "test", Version: "dev", InstanceID: "test-2",
		Level: "info", Output: &buf,
	})
	cfg := config.APIConfig{AppName: "antriaga", JobMaxPayloadBytes: 262144}

	// MySQL OK + Redis down -> 200 degraded
	var draining atomic.Bool
	app := httpadapter.NewRouter(cfg, log, httpadapter.RouterDeps{
		Readiness: handlers.ReadinessChecker{
			MySQLPing: func(context.Context) error { return nil },
			RedisPing: func(context.Context) error { return errors.New("redis down") },
			Draining:  &draining,
		},
	})
	resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/health/ready", nil))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var readyResp dto.HealthReadyResponse
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	require.NoError(t, json.Unmarshal(body, &readyResp))
	require.Equal(t, "degraded", readyResp.Status)
	require.Equal(t, "ok", readyResp.Dependencies.MySQL)
	require.Equal(t, "degraded", readyResp.Dependencies.Redis)

	// Draining -> 503 unavailable
	draining.Store(true)
	resp, err = app.Test(httptest.NewRequest(http.MethodGet, "/health/ready", nil))
	require.NoError(t, err)
	require.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
	_ = resp.Body.Close()
}

func TestJobsEndpoints_ContractsHeadersErrorsMetricsAndSwagger(t *testing.T) {
	var buf bytes.Buffer
	log := logger.New(logger.Options{
		Service: "antriaga", Component: "api", Environment: "test", Version: "dev", InstanceID: "test-3",
		Level: "info", Output: &buf,
	})
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	sampleJob := domain.Job{
		ID:             "019a9e11-330b-7e1e-bb8a-119511778801",
		ClientID:       "client-1",
		Queue:          "email",
		Type:           "email.send",
		PayloadVersion: 1,
		Status:         domain.JobStatusQueued,
		Attempts:       0,
		MaxAttempts:    5,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	creator := &fakeJobCreator{result: jobs.CreateJobResult{Job: sampleJob, Replayed: false}}
	querier := &fakeJobQuerier{
		job:     sampleJob,
		listRes: jobs.ListJobsResult{Jobs: []domain.Job{sampleJob}, Page: 1, Limit: 20, Total: 1},
		attempts: []domain.Attempt{
			{AttemptNumber: 1, Status: domain.AttemptStatusCompleted, StartedAt: now},
		},
	}
	m := metrics.NewAPIMetrics()
	cfg := config.APIConfig{
		AppName:             "antriaga",
		EnableSwagger:       true,
		AuthMaxAPIKeyLength: 256,
		JobMaxPayloadBytes:  1024, // small for testing 413
	}
	app := httpadapter.NewRouter(cfg, log, httpadapter.RouterDeps{
		Auth: fakeAuth{principal: domain.AuthPrincipal{
			ClientID: "client-1",
			APIKeyID: "key-1",
			Scopes:   []string{domain.ScopeJobsCreate, domain.ScopeJobsRead},
		}},
		JobCreator: creator,
		JobQuerier: querier,
		Metrics:    m,
	})

	apiKey := "ant_test_019a9e11-330b-7e1e-bb8a-119511778800_validsecret123456"

	// 1. POST /api/v1/jobs -> 202 + Location (no Idempotency-Replayed)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/jobs", strings.NewReader(`{"type":"email.send","payload":{"to":"a@b.com","subject":"Hi","template":"w"}}`))
	req.Header.Set(middleware.HeaderAPIKey, apiKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req)
	require.NoError(t, err)
	require.Equal(t, http.StatusAccepted, resp.StatusCode)
	require.Equal(t, "/api/v1/jobs/"+sampleJob.ID, resp.Header.Get("Location"))
	require.Empty(t, resp.Header.Get("Idempotency-Replayed"))
	_ = resp.Body.Close()

	// 2. Idempotent replay -> 202 + Location + Idempotency-Replayed: true
	creator.result.Replayed = true
	req = httptest.NewRequest(http.MethodPost, "/api/v1/jobs", strings.NewReader(`{}`))
	req.Header.Set(middleware.HeaderAPIKey, apiKey)
	req.Header.Set("Idempotency-Key", "k1")
	resp, err = app.Test(req)
	require.NoError(t, err)
	require.Equal(t, http.StatusAccepted, resp.StatusCode)
	require.Equal(t, "true", resp.Header.Get("Idempotency-Replayed"))
	_ = resp.Body.Close()

	// 3. Domain error mapping: 422 with details, 409, 429 + Retry-After, 503 + Retry-After, 413 body too large
	creator.err = &domain.ValidationError{
		Sentinel: domain.ErrUnsupportedPayloadVersion,
		Message:  "unsupported version",
		Details:  []domain.ValidationDetail{{Field: "payload_version", Reason: "unsupported"}},
	}
	req = httptest.NewRequest(http.MethodPost, "/api/v1/jobs", strings.NewReader(`{}`))
	req.Header.Set(middleware.HeaderAPIKey, apiKey)
	resp, err = app.Test(req)
	require.NoError(t, err)
	require.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
	var errResp dto.ErrorResponse
	b, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	require.NoError(t, json.Unmarshal(b, &errResp))
	require.Equal(t, "UNSUPPORTED_PAYLOAD_VERSION", errResp.Error.Code)
	require.Len(t, errResp.Error.Details, 1)

	creator.err = domain.ErrClientQueueLimitExceeded
	req = httptest.NewRequest(http.MethodPost, "/api/v1/jobs", strings.NewReader(`{}`))
	req.Header.Set(middleware.HeaderAPIKey, apiKey)
	resp, err = app.Test(req)
	require.NoError(t, err)
	require.Equal(t, http.StatusTooManyRequests, resp.StatusCode)
	require.NotEmpty(t, resp.Header.Get("Retry-After"))
	_ = resp.Body.Close()

	creator.err = domain.ErrSystemBackpressure
	req = httptest.NewRequest(http.MethodPost, "/api/v1/jobs", strings.NewReader(`{}`))
	req.Header.Set(middleware.HeaderAPIKey, apiKey)
	resp, err = app.Test(req)
	require.NoError(t, err)
	require.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
	require.NotEmpty(t, resp.Header.Get("Retry-After"))
	_ = resp.Body.Close()
	creator.err = nil

	// 413 Payload Too Large (> 1024 bytes)
	bigBody := `{"x":"` + strings.Repeat("a", 2048) + `"}`
	req = httptest.NewRequest(http.MethodPost, "/api/v1/jobs", strings.NewReader(bigBody))
	req.Header.Set(middleware.HeaderAPIKey, apiKey)
	resp, err = app.Test(req)
	require.NoError(t, err)
	require.Equal(t, http.StatusRequestEntityTooLarge, resp.StatusCode)
	_ = resp.Body.Close()

	// 4. GET /api/v1/jobs, GET /api/v1/jobs/:id, GET /api/v1/jobs/:id/attempts
	req = httptest.NewRequest(http.MethodGet, "/api/v1/jobs?page=1&limit=20", nil)
	req.Header.Set(middleware.HeaderAPIKey, apiKey)
	resp, err = app.Test(req)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	_ = resp.Body.Close()

	req = httptest.NewRequest(http.MethodGet, "/api/v1/jobs/"+sampleJob.ID, nil)
	req.Header.Set(middleware.HeaderAPIKey, apiKey)
	resp, err = app.Test(req)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	_ = resp.Body.Close()

	req = httptest.NewRequest(http.MethodGet, "/api/v1/jobs/"+sampleJob.ID+"/attempts", nil)
	req.Header.Set(middleware.HeaderAPIKey, apiKey)
	resp, err = app.Test(req)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var attResp dto.AttemptListResponse
	b, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	require.NoError(t, json.Unmarshal(b, &attResp))
	require.Len(t, attResp.Data, 1)

	// 5. GET /metrics contains antriaga_jobs_created_total
	resp, err = app.Test(httptest.NewRequest(http.MethodGet, "/metrics", nil))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	metricsBody, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	require.Contains(t, string(metricsBody), "antriaga_jobs_created_total")

	// 6. GET /swagger/doc.json serves generated Swagger 2.0 spec
	resp, err = app.Test(httptest.NewRequest(http.MethodGet, "/swagger/doc.json", nil))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	swagBody, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	require.Contains(t, string(swagBody), `"swagger": "2.0"`)
	require.Contains(t, string(swagBody), `"basePath": "/"`)
	require.Contains(t, string(swagBody), `"/api/v1/jobs"`)
	require.Contains(t, string(swagBody), `"/health/live"`)
}
