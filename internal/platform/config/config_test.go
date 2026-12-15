package config_test

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/lathief/Antriaga/internal/platform/config"
	"github.com/stretchr/testify/require"
)

func mapLookup(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) {
		v, ok := m[k]
		return v, ok
	}
}

func TestLoadAPI_Defaults(t *testing.T) {
	cfg, err := config.LoadAPI(mapLookup(map[string]string{}))
	require.NoError(t, err)
	require.Equal(t, "local", cfg.AppEnv)
	require.Equal(t, "antriaga", cfg.AppName)
	require.Equal(t, ":8080", cfg.HTTPAddr)
	require.True(t, cfg.EnableSwagger)
	require.Equal(t, "info", cfg.LogLevel)
	require.Equal(t, "json", cfg.LogFormat)
	require.Equal(t, 4096, cfg.LogMaxMessageBytes)
	require.Equal(t, 262144, cfg.JobMaxPayloadBytes)
}

func TestLoadAPI_InvalidValuesNeverLeakSecrets(t *testing.T) {
	secretVal := "super-secret-invalid-pepper-value-12345"
	_, err := config.LoadAPI(mapLookup(map[string]string{
		"AUTH_KEY_PEPPER_B64": secretVal,
	}))
	require.Error(t, err)
	require.False(t, strings.Contains(err.Error(), secretVal), "error leaked secret value")

	shortSecret := base64.StdEncoding.EncodeToString([]byte("too-short-secret"))
	_, err = config.LoadAPI(mapLookup(map[string]string{
		"AUTH_KEY_PEPPER_B64": shortSecret,
	}))
	require.Error(t, err)
	require.False(t, strings.Contains(err.Error(), shortSecret), "error leaked short secret value")
}

func TestLoadAPI_ValidPepperAndValidationErrors(t *testing.T) {
	validPepper := base64.StdEncoding.EncodeToString(make([]byte, 32))
	cfg, err := config.LoadAPI(mapLookup(map[string]string{
		"APP_ENV":               "production",
		"LOG_LEVEL":             "warn",
		"AUTH_KEY_PEPPER_B64":   validPepper,
		"LOG_MAX_MESSAGE_BYTES": "2048",
	}))
	require.NoError(t, err)
	require.Equal(t, "production", cfg.AppEnv)
	require.False(t, cfg.EnableSwagger)
	require.Equal(t, 2048, cfg.LogMaxMessageBytes)

	cases := []map[string]string{
		{"APP_ENV": "invalid"},
		{"LOG_LEVEL": "trace"},
		{"LOG_FORMAT": "text"},
		{"LOG_MAX_MESSAGE_BYTES": "0"},
		{"ENABLE_SWAGGER": "notabool"},
	}
	for _, tc := range cases {
		_, err := config.LoadAPI(mapLookup(tc))
		require.Error(t, err)
	}
}

func TestLoadMaintenanceAndWorkerValidation(t *testing.T) {
	mCfg, err := config.LoadMaintenance(mapLookup(map[string]string{
		"MYSQL_DSN": "user:pass@tcp(127.0.0.1:3306)/antriaga?parseTime=true&loc=UTC",
	}))
	require.NoError(t, err)
	require.Equal(t, ":9100", mCfg.MetricsAddr)
	require.Equal(t, "antriaga-workers", mCfg.RedisConsumerGroup)

	// Publish timeout must be strictly shorter than outbox lease TTL (§9.1).
	_, err = config.LoadMaintenance(mapLookup(map[string]string{
		"MYSQL_DSN":              "user:pass@tcp(127.0.0.1:3306)/antriaga?parseTime=true&loc=UTC",
		"OUTBOX_LEASE_TTL":       "5s",
		"OUTBOX_PUBLISH_TIMEOUT": "5s",
	}))
	require.Error(t, err)

	wCfg, err := config.LoadWorker(mapLookup(map[string]string{
		"MYSQL_DSN":                   "user:pass@tcp(127.0.0.1:3306)/antriaga?parseTime=true&loc=UTC",
		"MOCK_WEBHOOK_SIGNING_SECRET": "test-signing-secret",
	}))
	require.NoError(t, err)
	require.Equal(t, 10, wCfg.WorkerConcurrency)
	require.Equal(t, 10, wCfg.RedisConsumeBatchMax)

	// Missing webhook signing secret or heartbeat >= lease TTL fails fast without leaking secret.
	_, err = config.LoadWorker(mapLookup(map[string]string{
		"MYSQL_DSN": "user:pass@tcp(127.0.0.1:3306)/antriaga?parseTime=true&loc=UTC",
	}))
	require.Error(t, err)

	_, err = config.LoadWorker(mapLookup(map[string]string{
		"MYSQL_DSN":                   "user:pass@tcp(127.0.0.1:3306)/antriaga?parseTime=true&loc=UTC",
		"MOCK_WEBHOOK_SIGNING_SECRET": "test-signing-secret",
		"JOB_LEASE_TTL":               "30s",
		"JOB_HEARTBEAT_INTERVAL":      "30s",
	}))
	require.Error(t, err)
}
