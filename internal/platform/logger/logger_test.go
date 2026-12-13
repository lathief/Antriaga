package logger_test

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/lathief/Antriaga/internal/platform/logger"
	"github.com/stretchr/testify/require"
)

func TestLogger_RedactsSensitiveFieldsAndKeepsSafeIDs(t *testing.T) {
	var buf bytes.Buffer
	log := logger.New(logger.Options{
		Service:         "antriaga",
		Component:       "api",
		Environment:     "test",
		Version:         "dev",
		InstanceID:      "inst-1",
		Level:           "debug",
		MaxMessageBytes: 128,
		Output:          &buf,
	})

	log.Info("auth check",
		slog.String("event", "auth.checked"),
		slog.String("api_key_id", "key-uuid-123"),
		slog.Int("payload_version", 1),
		slog.String("X-API-Key", "ant_test_secret_value"),
		slog.String("authorization", "Bearer top-secret"),
		slog.String("lease_token", "lease-secret-uuid"),
		slog.String("mysql_dsn", "user:pass@tcp(mysql:3306)/db"),
		slog.String("pepper", "raw-pepper"),
		slog.String("payload", `{"to":"alice@example.com"}`),
		slog.String("note", strings.Repeat("a", 200)),
	)

	var rec map[string]any
	require.NoError(t, json.Unmarshal(buf.Bytes(), &rec))
	require.Equal(t, "antriaga", rec["service"])
	require.Equal(t, "api", rec["component"])
	require.Equal(t, "key-uuid-123", rec["api_key_id"])
	require.Equal(t, float64(1), rec["payload_version"])

	for _, redactedKey := range []string{"X-API-Key", "authorization", "lease_token", "mysql_dsn", "pepper", "payload"} {
		require.Equal(t, "[REDACTED]", rec[redactedKey], "expected %s to be redacted", redactedKey)
	}

	raw := buf.String()
	for _, leak := range []string{"ant_test_secret_value", "top-secret", "lease-secret-uuid", "user:pass", "raw-pepper", "alice@example.com"} {
		require.NotContains(t, raw, leak)
	}

	note, ok := rec["note"].(string)
	require.True(t, ok)
	require.LessOrEqual(t, len(note), 128)
	require.True(t, strings.HasSuffix(note, "...[truncated]"))
}
