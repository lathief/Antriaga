//go:build integration

package integration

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
	"github.com/lathief/Antriaga/internal/adapters/outbound/mysql"
	"github.com/lathief/Antriaga/internal/adapters/outbound/system"
	"github.com/lathief/Antriaga/internal/application/administration"
	"github.com/lathief/Antriaga/internal/application/authentication"
	"github.com/lathief/Antriaga/internal/application/capacity"
	"github.com/lathief/Antriaga/internal/application/jobs"
	"github.com/lathief/Antriaga/internal/domain"
	"github.com/lathief/Antriaga/internal/platform/config"
	"github.com/lathief/Antriaga/internal/platform/credentials"
	"github.com/lathief/Antriaga/internal/platform/logger"
	"github.com/lathief/Antriaga/internal/platform/metrics"
	"github.com/stretchr/testify/require"
)

func TestM1EndToEnd_HTTPWithMySQL84AndCrossClientIsolation(t *testing.T) {
	env := newIsolatedMySQL(t)
	runMigrationsUp(t, env.DB)

	ctx := context.Background()
	pepper := bytes.Repeat([]byte{0xab}, 32)
	clk := system.RealClock{}
	ids := system.UUIDv7Generator{}
	reg := domain.NewCoreMVPRegistry()

	var logBuf bytes.Buffer
	log := logger.New(logger.Options{
		Service: "antriaga", Component: "api", Environment: "test", Version: "dev", InstanceID: "e2e-m1",
		Level: "info", Output: &logBuf,
	})

	clientRepo := mysql.NewClientRepository(env.DB)
	keyRepo := mysql.NewAPIKeyRepository(env.DB)
	jobRepo := mysql.NewJobRepository(env.DB)
	outboxRepo := mysql.NewOutboxRepository(env.DB)
	attemptRepo := mysql.NewAttemptRepository(env.DB)

	adminSvc, err := administration.NewService(
		mysql.NewAdminUnitOfWork(env.DB), clientRepo, keyRepo, credentials.Service{}, ids, clk, reg, log,
		administration.Config{Pepper: pepper, PepperVersion: 1, Environment: "test", DefaultExpiry: 24 * time.Hour},
	)
	require.NoError(t, err)

	_, err = adminSvc.CreateClient(ctx, administration.CreateClientInput{Code: "client-a", Name: "Client A"})
	require.NoError(t, err)
	_, err = adminSvc.CreateClient(ctx, administration.CreateClientInput{Code: "client-b", Name: "Client B"})
	require.NoError(t, err)

	keyA, err := adminSvc.IssueAPIKey(ctx, administration.IssueAPIKeyInput{
		ClientCode: "client-a", Label: "primary", Scopes: []string{domain.ScopeJobsCreate, domain.ScopeJobsRead},
	})
	require.NoError(t, err)
	keyAReadOnly, err := adminSvc.IssueAPIKey(ctx, administration.IssueAPIKeyInput{
		ClientCode: "client-a", Label: "readonly", Scopes: []string{domain.ScopeJobsRead},
	})
	require.NoError(t, err)
	keyB, err := adminSvc.IssueAPIKey(ctx, administration.IssueAPIKeyInput{
		ClientCode: "client-b", Label: "primary", Scopes: []string{domain.ScopeJobsCreate, domain.ScopeJobsRead},
	})
	require.NoError(t, err)

	authSvc, err := authentication.NewService(keyRepo, credentials.Service{}, clk, log, authentication.Config{
		Pepper: pepper, ExpectedEnvironment: "test", MaxKeyLength: 256,
	})
	require.NoError(t, err)

	createSvc := jobs.NewCreateService(mysql.NewCreateJobUnitOfWork(env.DB), jobRepo, outboxRepo, ids, reg, log, jobs.CreateConfig{})
	querySvc := jobs.NewQueryService(jobRepo, attemptRepo, reg)
	apiMetrics := metrics.NewAPIMetrics()
	var draining atomic.Bool

	app := httpadapter.NewRouter(config.APIConfig{
		AppName:             "antriaga",
		EnableSwagger:       true,
		AuthMaxAPIKeyLength: 256,
		JobMaxPayloadBytes:  262144,
	}, log, httpadapter.RouterDeps{
		Auth:           authSvc,
		PreAuthLimiter: capacity.NewLocalTokenBucketLimiter(100, 1000, clk),
		ClientLimiter:  capacity.NewLocalTokenBucketLimiter(50, 1000, clk),
		JobCreator:     createSvc,
		JobQuerier:     querySvc,
		Metrics:        apiMetrics,
		Readiness: handlers.ReadinessChecker{
			MySQLPing: func(pCtx context.Context) error { return env.DB.PingContext(pCtx) },
			RedisPing: func(context.Context) error { return errors.New("redis intentionally offline") },
			Draining:  &draining,
		},
	})

	// 1. Readiness works without Redis (200 degraded)
	resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/health/ready", nil))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	_ = resp.Body.Close()

	// 2. Submit email.send as Client A -> 202 + Location + queued + outbox due
	req := httptest.NewRequest(http.MethodPost, "/api/v1/jobs", strings.NewReader(`{"type":"email.send","payload":{"to":"user@example.com","subject":"Hello","template":"welcome"}}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(middleware.HeaderAPIKey, keyA.Plaintext)
	req.Header.Set("Idempotency-Key", "e2e-email-1")
	resp, err = app.Test(req)
	require.NoError(t, err)
	require.Equal(t, http.StatusAccepted, resp.StatusCode)
	var created dto.JobResponse
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	require.NoError(t, json.Unmarshal(body, &created))
	require.Equal(t, "queued", created.Data.Status)
	require.Equal(t, "/api/v1/jobs/"+created.Data.ID, resp.Header.Get("Location"))
	require.Empty(t, resp.Header.Get("Idempotency-Replayed"))

	// 3. Idempotent replay -> 202 + Idempotency-Replayed: true + same job ID
	req = httptest.NewRequest(http.MethodPost, "/api/v1/jobs", strings.NewReader(`{ "payload":{"template":"welcome","subject":"Hello","to":"user@example.com"}, "type":"email.send", "max_attempts": 5 }`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(middleware.HeaderAPIKey, keyA.Plaintext)
	req.Header.Set("Idempotency-Key", "e2e-email-1")
	resp, err = app.Test(req)
	require.NoError(t, err)
	require.Equal(t, http.StatusAccepted, resp.StatusCode)
	require.Equal(t, "true", resp.Header.Get("Idempotency-Replayed"))
	var replayed dto.JobResponse
	body, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	require.NoError(t, json.Unmarshal(body, &replayed))
	require.Equal(t, created.Data.ID, replayed.Data.ID)

	// 4. Conflicting payload with same key -> 409 IDEMPOTENCY_CONFLICT
	req = httptest.NewRequest(http.MethodPost, "/api/v1/jobs", strings.NewReader(`{"type":"email.send","payload":{"to":"other@example.com","subject":"Hello","template":"welcome"}}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(middleware.HeaderAPIKey, keyA.Plaintext)
	req.Header.Set("Idempotency-Key", "e2e-email-1")
	resp, err = app.Test(req)
	require.NoError(t, err)
	require.Equal(t, http.StatusConflict, resp.StatusCode)
	_ = resp.Body.Close()

	// 5. Submit webhook.deliver preserving numeric tokens verbatim in MySQL
	whBody := `{"type":"webhook.deliver","payload":{"event":"order.paid","reference_id":"ORD-1","data":{"big":9007199254740993,"precise":0.123456789012345678901,"dec":1.0}}}`
	req = httptest.NewRequest(http.MethodPost, "/api/v1/jobs", strings.NewReader(whBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(middleware.HeaderAPIKey, keyA.Plaintext)
	resp, err = app.Test(req)
	require.NoError(t, err)
	require.Equal(t, http.StatusAccepted, resp.StatusCode)
	var whCreated dto.JobResponse
	body, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	require.NoError(t, json.Unmarshal(body, &whCreated))
	var storedPayload string
	require.NoError(t, env.DB.QueryRowContext(ctx, `SELECT payload FROM jobs WHERE id = ?`, whCreated.Data.ID).Scan(&storedPayload))
	require.Contains(t, storedPayload, "9007199254740993")
	require.Contains(t, storedPayload, "0.123456789012345678901")
	require.Contains(t, storedPayload, "1.0")

	// 6. Cross-client isolation: Client B gets 404 on Client A's job & attempts, and 0 rows in list
	req = httptest.NewRequest(http.MethodGet, "/api/v1/jobs/"+created.Data.ID, nil)
	req.Header.Set(middleware.HeaderAPIKey, keyB.Plaintext)
	resp, err = app.Test(req)
	require.NoError(t, err)
	require.Equal(t, http.StatusNotFound, resp.StatusCode)
	_ = resp.Body.Close()

	req = httptest.NewRequest(http.MethodGet, "/api/v1/jobs/"+created.Data.ID+"/attempts", nil)
	req.Header.Set(middleware.HeaderAPIKey, keyB.Plaintext)
	resp, err = app.Test(req)
	require.NoError(t, err)
	require.Equal(t, http.StatusNotFound, resp.StatusCode)
	_ = resp.Body.Close()

	req = httptest.NewRequest(http.MethodGet, "/api/v1/jobs", nil)
	req.Header.Set(middleware.HeaderAPIKey, keyB.Plaintext)
	resp, err = app.Test(req)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var listB dto.JobListResponse
	body, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	require.NoError(t, json.Unmarshal(body, &listB))
	require.Equal(t, int64(0), listB.Meta.Total)

	// 7. Read-only key rejected on POST with 403 INSUFFICIENT_SCOPE; unsupported version -> 422
	req = httptest.NewRequest(http.MethodPost, "/api/v1/jobs", strings.NewReader(`{"type":"email.send","payload":{"to":"u@e.com","subject":"s","template":"t"}}`))
	req.Header.Set(middleware.HeaderAPIKey, keyAReadOnly.Plaintext)
	resp, err = app.Test(req)
	require.NoError(t, err)
	require.Equal(t, http.StatusForbidden, resp.StatusCode)
	_ = resp.Body.Close()

	req = httptest.NewRequest(http.MethodPost, "/api/v1/jobs", strings.NewReader(`{"type":"email.send","payload_version":99,"payload":{"to":"u@e.com","subject":"s","template":"t"}}`))
	req.Header.Set(middleware.HeaderAPIKey, keyA.Plaintext)
	resp, err = app.Test(req)
	require.NoError(t, err)
	require.Equal(t, http.StatusUnprocessableEntity, resp.StatusCode)
	_ = resp.Body.Close()

	// 8. Ensure NO raw API keys or pepper ever leaked into structured logs
	require.NotContains(t, logBuf.String(), keyA.Plaintext)
	require.NotContains(t, logBuf.String(), keyB.Plaintext)
	require.NotContains(t, logBuf.String(), keyAReadOnly.Plaintext)
}
