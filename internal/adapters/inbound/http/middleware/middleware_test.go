package middleware_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/lathief/Antriaga/internal/adapters/inbound/http/middleware"
	"github.com/lathief/Antriaga/internal/application/authentication"
	"github.com/lathief/Antriaga/internal/application/capacity"
	"github.com/lathief/Antriaga/internal/domain"
	"github.com/lathief/Antriaga/internal/platform/metrics"
	"github.com/stretchr/testify/require"
)

type stubClock struct{ now time.Time }

func (s stubClock) Now() time.Time { return s.now }

type stubAuth struct {
	calls     atomic.Int64
	principal domain.AuthPrincipal
	err       error
}

func (s *stubAuth) Authenticate(_ context.Context, _ string) (domain.AuthPrincipal, error) {
	s.calls.Add(1)
	if s.err != nil {
		return domain.AuthPrincipal{}, s.err
	}
	return s.principal, nil
}

func TestAuthScopeAndRateLimitMiddleware(t *testing.T) {
	clk := stubClock{now: time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)}
	auth := &stubAuth{
		principal: domain.AuthPrincipal{
			ClientID: "client-1",
			APIKeyID: "key-1",
			Scopes:   []string{domain.ScopeJobsRead},
		},
	}
	preAuthLimiter := capacity.NewLocalTokenBucketLimiter(6, 100, clk)
	clientLimiter := capacity.NewLocalTokenBucketLimiter(2, 100, clk)
	apiMetrics := metrics.NewAPIMetrics()

	app := fiber.New()
	app.Use(middleware.RequestID())
	app.Use(middleware.PreAuthIPRateLimit(preAuthLimiter))
	app.Use(middleware.Auth(auth, 256, apiMetrics))
	app.Use(middleware.ClientRateLimit(clientLimiter))
	app.Get("/read", middleware.RequireScope(domain.ScopeJobsRead, apiMetrics), func(c fiber.Ctx) error {
		p, _ := middleware.GetPrincipal(c)
		return c.JSON(fiber.Map{"client_id": p.ClientID})
	})
	app.Post("/write", middleware.RequireScope(domain.ScopeJobsCreate, apiMetrics), func(c fiber.Ctx) error {
		return c.SendStatus(fiber.StatusAccepted)
	})

	// Missing X-API-Key -> 401
	resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/read", nil))
	require.NoError(t, err)
	require.Equal(t, http.StatusUnauthorized, resp.StatusCode)
	_ = resp.Body.Close()

	// Duplicate X-API-Key header -> 401 without calling Authenticator
	beforeCalls := auth.calls.Load()
	dupReq := httptest.NewRequest(http.MethodGet, "/read", nil)
	dupReq.Header.Add(middleware.HeaderAPIKey, "ant_test_a_1234567890123456")
	dupReq.Header.Add(middleware.HeaderAPIKey, "ant_test_b_1234567890123456")
	resp, err = app.Test(dupReq)
	require.NoError(t, err)
	require.Equal(t, http.StatusUnauthorized, resp.StatusCode)
	require.Equal(t, beforeCalls, auth.calls.Load())
	_ = resp.Body.Close()

	// Oversized X-API-Key -> 401 without calling Authenticator
	bigReq := httptest.NewRequest(http.MethodGet, "/read", nil)
	bigReq.Header.Set(middleware.HeaderAPIKey, strings.Repeat("a", 300))
	resp, err = app.Test(bigReq)
	require.NoError(t, err)
	require.Equal(t, http.StatusUnauthorized, resp.StatusCode)
	require.Equal(t, beforeCalls, auth.calls.Load())
	_ = resp.Body.Close()

	// Insufficient scope -> 403 INSUFFICIENT_SCOPE
	writeReq := httptest.NewRequest(http.MethodPost, "/write", nil)
	writeReq.Header.Set(middleware.HeaderAPIKey, "ant_test_key_validsecret123456")
	resp, err = app.Test(writeReq)
	require.NoError(t, err)
	require.Equal(t, http.StatusForbidden, resp.StatusCode)
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	var env middleware.ErrorEnvelope
	require.NoError(t, json.Unmarshal(body, &env))
	require.Equal(t, "INSUFFICIENT_SCOPE", env.Error.Code)

	// Valid scope -> 200 (2nd token of client bucket)
	readReq := httptest.NewRequest(http.MethodGet, "/read", nil)
	readReq.Header.Set(middleware.HeaderAPIKey, "ant_test_key_validsecret123456")
	resp, err = app.Test(readReq)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	_ = resp.Body.Close()

	// Invalid API key returned by Authenticator -> 401 + invalid_key metric
	auth.err = domain.ErrInvalidAPIKey
	badReq := httptest.NewRequest(http.MethodGet, "/read", nil)
	badReq.Header.Set(middleware.HeaderAPIKey, "ant_test_key_wrongsecret123456")
	resp, err = app.Test(badReq)
	require.NoError(t, err)
	require.Equal(t, http.StatusUnauthorized, resp.StatusCode)
	_ = resp.Body.Close()
	auth.err = nil

	// Pre-auth IP bucket exhausted (6 requests already sent) -> 429 BEFORE auth DB call
	beforePreAuth := auth.calls.Load()
	floodReq := httptest.NewRequest(http.MethodGet, "/read", nil)
	floodReq.Header.Set(middleware.HeaderAPIKey, "ant_test_random_1234567890123456")
	resp, err = app.Test(floodReq)
	require.NoError(t, err)
	require.Equal(t, http.StatusTooManyRequests, resp.StatusCode)
	require.NotEmpty(t, resp.Header.Get("Retry-After"))
	require.Equal(t, beforePreAuth, auth.calls.Load(), "pre-auth IP limiter must stop flood before auth DB lookup")
	_ = resp.Body.Close()

	rec := httptest.NewRecorder()
	apiMetrics.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	metricsOut := rec.Body.String()
	require.Contains(t, metricsOut, `antriaga_api_auth_failed_total{reason="missing_key"} 1`)
	require.Contains(t, metricsOut, `antriaga_api_auth_failed_total{reason="duplicate_key"} 1`)
	require.Contains(t, metricsOut, `antriaga_api_auth_failed_total{reason="invalid_key_length"} 1`)
	require.Contains(t, metricsOut, `antriaga_api_auth_failed_total{reason="insufficient_scope"} 1`)
	require.Contains(t, metricsOut, `antriaga_api_auth_failed_total{reason="invalid_key"} 1`)
}

func TestAuthMiddleware_FailClosed503OnDBOutage(t *testing.T) {
	auth := &stubAuth{err: authentication.ErrAuthBackendUnavailable}
	apiMetrics := metrics.NewAPIMetrics()
	app := fiber.New()
	app.Use(middleware.RequestID())
	app.Use(middleware.Auth(auth, 256, apiMetrics))
	app.Get("/read", func(c fiber.Ctx) error { return c.SendStatus(fiber.StatusOK) })

	req := httptest.NewRequest(http.MethodGet, "/read", nil)
	req.Header.Set(middleware.HeaderAPIKey, "ant_test_key_validsecret123456")
	resp, err := app.Test(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)

	var env middleware.ErrorEnvelope
	body, _ := io.ReadAll(resp.Body)
	require.NoError(t, json.Unmarshal(body, &env))
	require.Equal(t, "SERVICE_UNAVAILABLE", env.Error.Code)

	rec := httptest.NewRecorder()
	apiMetrics.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	require.Contains(t, rec.Body.String(), `antriaga_api_auth_failed_total{reason="backend_unavailable"} 1`)
}
