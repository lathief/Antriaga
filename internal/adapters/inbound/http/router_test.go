package httpadapter_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	httpadapter "github.com/lathief/Antriaga/internal/adapters/inbound/http"
	"github.com/lathief/Antriaga/internal/adapters/inbound/http/middleware"
	"github.com/lathief/Antriaga/internal/platform/config"
	"github.com/lathief/Antriaga/internal/platform/logger"
	"github.com/stretchr/testify/require"
)

func TestHealthLive_ReturnsOKAndCorrelatesRequestID(t *testing.T) {
	var buf bytes.Buffer
	log := logger.New(logger.Options{
		Service:     "antriaga",
		Component:   "api",
		Environment: "test",
		Version:     "dev",
		InstanceID:  "test-1",
		Level:       "info",
		Output:      &buf,
	})

	cfg := config.APIConfig{
		AppName:              "antriaga",
		JobMaxPayloadBytes:   262144,
		LogAccessHealthcheck: true,
	}
	app := httpadapter.NewRouter(cfg, log)

	req := httptest.NewRequest(http.MethodGet, "/health/live", nil)
	req.Header.Set(middleware.HeaderRequestID, "req-caller-123")
	resp, err := app.Test(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()

	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Equal(t, "req-caller-123", resp.Header.Get(middleware.HeaderRequestID))

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	var payload map[string]string
	require.NoError(t, json.Unmarshal(body, &payload))
	require.Equal(t, "ok", payload["status"])

	var logRec map[string]any
	require.NoError(t, json.Unmarshal(buf.Bytes(), &logRec))
	require.Equal(t, logger.EventHTTPRequestCompleted, logRec["event"])
	require.Equal(t, "req-caller-123", logRec["request_id"])
	require.Equal(t, float64(http.StatusOK), logRec["http_status"])
}

func TestHealthLive_GeneratesRequestIDAndSkipsLogByDefault(t *testing.T) {
	var buf bytes.Buffer
	log := logger.New(logger.Options{
		Service:     "antriaga",
		Component:   "api",
		Environment: "test",
		Version:     "dev",
		InstanceID:  "test-2",
		Level:       "info",
		Output:      &buf,
	})

	cfg := config.APIConfig{
		AppName:              "antriaga",
		JobMaxPayloadBytes:   262144,
		LogAccessHealthcheck: false,
	}
	app := httpadapter.NewRouter(cfg, log)

	req := httptest.NewRequest(http.MethodGet, "/health/live", nil)
	resp, err := app.Test(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()

	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.NotEmpty(t, resp.Header.Get(middleware.HeaderRequestID))
	require.Empty(t, buf.String(), "healthcheck access log should be suppressed when LOG_ACCESS_HEALTHCHECK=false")
}
