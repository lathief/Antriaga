package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// APIConfig holds validated runtime configuration for the api binary.
type APIConfig struct {
	AppEnv               string
	AppName              string
	Version              string
	HTTPAddr             string
	EnableSwagger        bool
	LogLevel             string
	LogFormat            string
	LogIncludeSource     bool
	LogAccessHealthcheck bool
	LogMaxMessageBytes   int

	MySQLDSN             string
	MySQLMaxOpenConns    int
	MySQLMaxIdleConns    int
	MySQLConnMaxLifetime time.Duration

	RedisAddr string

	AuthKeyPepper           []byte
	APIKeyEnvironment       string
	AuthMaxAPIKeyLength     int
	PreAuthRateLimitPerIP   int
	RateLimitPerClientRPS   int
	RateLimitMaxClients     int
	MaxOutstandingPerClient int
	OutstandingHighWater    int
	OutboxHighWater         int
	JobDefaultMaxAttempts   int
	JobMaxPayloadBytes      int
}

// AdminConfig holds validated runtime configuration for cmd/admin (§27.3).
type AdminConfig struct {
	AppEnv                  string
	AppName                 string
	Version                 string
	LogLevel                string
	LogMaxMessageBytes      int
	MySQLDSN                string
	AuthKeyPepper           []byte
	APIKeyEnvironment       string
	APIKeyDefaultExpiryDays int
}

// LoadAPIFromEnv loads and validates APIConfig from process environment variables.
func LoadAPIFromEnv() (APIConfig, error) {
	return LoadAPI(os.LookupEnv)
}

// LoadAPI loads and validates APIConfig using a custom lookup function.
// Validation errors never include raw values of secret variables.
func LoadAPI(lookup func(string) (string, bool)) (APIConfig, error) {
	cfg := APIConfig{
		AppEnv:            getString(lookup, "APP_ENV", "local"),
		AppName:           getString(lookup, "APP_NAME", "antriaga"),
		Version:           getString(lookup, "APP_VERSION", "dev"),
		HTTPAddr:          getString(lookup, "HTTP_ADDR", ":8080"),
		LogLevel:          strings.ToLower(getString(lookup, "LOG_LEVEL", "info")),
		LogFormat:         strings.ToLower(getString(lookup, "LOG_FORMAT", "json")),
		MySQLDSN:          getString(lookup, "MYSQL_DSN", ""),
		RedisAddr:         getString(lookup, "REDIS_ADDR", ""),
		APIKeyEnvironment: strings.ToLower(getString(lookup, "API_KEY_ENVIRONMENT", "test")),
	}

	var err error
	if cfg.EnableSwagger, err = getBool(lookup, "ENABLE_SWAGGER", cfg.AppEnv == "local"); err != nil {
		return APIConfig{}, err
	}
	if cfg.LogIncludeSource, err = getBool(lookup, "LOG_INCLUDE_SOURCE", false); err != nil {
		return APIConfig{}, err
	}
	if cfg.LogAccessHealthcheck, err = getBool(lookup, "LOG_ACCESS_HEALTHCHECK", false); err != nil {
		return APIConfig{}, err
	}
	if cfg.LogMaxMessageBytes, err = getPositiveInt(lookup, "LOG_MAX_MESSAGE_BYTES", 4096); err != nil {
		return APIConfig{}, err
	}
	if cfg.MySQLMaxOpenConns, err = getPositiveInt(lookup, "MYSQL_MAX_OPEN_CONNS", 25); err != nil {
		return APIConfig{}, err
	}
	if cfg.MySQLMaxIdleConns, err = getPositiveInt(lookup, "MYSQL_MAX_IDLE_CONNS", 10); err != nil {
		return APIConfig{}, err
	}
	if cfg.MySQLConnMaxLifetime, err = getPositiveDuration(lookup, "MYSQL_CONN_MAX_LIFETIME", 30*time.Minute); err != nil {
		return APIConfig{}, err
	}
	if cfg.AuthMaxAPIKeyLength, err = getPositiveInt(lookup, "AUTH_MAX_API_KEY_LENGTH", 256); err != nil {
		return APIConfig{}, err
	}
	if cfg.PreAuthRateLimitPerIP, err = getPositiveInt(lookup, "API_PREAUTH_RATE_LIMIT_PER_IP_RPS", 50); err != nil {
		return APIConfig{}, err
	}
	if cfg.RateLimitPerClientRPS, err = getPositiveInt(lookup, "API_RATE_LIMIT_PER_CLIENT_RPS", 20); err != nil {
		return APIConfig{}, err
	}
	if cfg.RateLimitMaxClients, err = getPositiveInt(lookup, "API_RATE_LIMIT_MAX_CLIENTS", 10000); err != nil {
		return APIConfig{}, err
	}
	if cfg.MaxOutstandingPerClient, err = getPositiveInt(lookup, "API_MAX_OUTSTANDING_PER_CLIENT", 1000); err != nil {
		return APIConfig{}, err
	}
	if cfg.OutstandingHighWater, err = getPositiveInt(lookup, "API_OUTSTANDING_HIGH_WATERMARK", 20000); err != nil {
		return APIConfig{}, err
	}
	if cfg.OutboxHighWater, err = getPositiveInt(lookup, "API_OUTBOX_HIGH_WATERMARK", 10000); err != nil {
		return APIConfig{}, err
	}
	if cfg.JobDefaultMaxAttempts, err = getPositiveInt(lookup, "JOB_DEFAULT_MAX_ATTEMPTS", 5); err != nil {
		return APIConfig{}, err
	}
	if cfg.JobMaxPayloadBytes, err = getPositiveInt(lookup, "JOB_MAX_PAYLOAD_BYTES", 262144); err != nil {
		return APIConfig{}, err
	}

	if err := validateCommon(cfg.AppEnv, cfg.LogLevel, cfg.LogFormat, cfg.APIKeyEnvironment); err != nil {
		return APIConfig{}, err
	}
	if strings.TrimSpace(cfg.HTTPAddr) == "" {
		return APIConfig{}, errors.New("config: HTTP_ADDR must not be empty")
	}

	if rawPepper, ok := lookup("AUTH_KEY_PEPPER_B64"); ok && strings.TrimSpace(rawPepper) != "" {
		pepper, err := DecodePepperB64(rawPepper)
		if err != nil {
			return APIConfig{}, err
		}
		cfg.AuthKeyPepper = pepper
	}

	return cfg, nil
}

// LoadAdminFromEnv loads and validates AdminConfig from process environment variables.
func LoadAdminFromEnv() (AdminConfig, error) {
	return LoadAdmin(os.LookupEnv)
}

// LoadAdmin loads and validates AdminConfig. Fails fast if MYSQL_DSN or AUTH_KEY_PEPPER_B64 is missing/invalid.
func LoadAdmin(lookup func(string) (string, bool)) (AdminConfig, error) {
	cfg := AdminConfig{
		AppEnv:            getString(lookup, "APP_ENV", "local"),
		AppName:           getString(lookup, "APP_NAME", "antriaga"),
		Version:           getString(lookup, "APP_VERSION", "dev"),
		LogLevel:          strings.ToLower(getString(lookup, "LOG_LEVEL", "info")),
		MySQLDSN:          getString(lookup, "MYSQL_DSN", ""),
		APIKeyEnvironment: strings.ToLower(getString(lookup, "API_KEY_ENVIRONMENT", "test")),
	}
	var err error
	if cfg.LogMaxMessageBytes, err = getPositiveInt(lookup, "LOG_MAX_MESSAGE_BYTES", 4096); err != nil {
		return AdminConfig{}, err
	}
	if cfg.APIKeyDefaultExpiryDays, err = getPositiveInt(lookup, "API_KEY_DEFAULT_EXPIRY_DAYS", 90); err != nil {
		return AdminConfig{}, err
	}
	if err := validateCommon(cfg.AppEnv, cfg.LogLevel, "json", cfg.APIKeyEnvironment); err != nil {
		return AdminConfig{}, err
	}
	if cfg.MySQLDSN == "" {
		return AdminConfig{}, errors.New("config: MYSQL_DSN is required")
	}
	rawPepper, _ := lookup("AUTH_KEY_PEPPER_B64")
	pepper, err := DecodePepperB64(rawPepper)
	if err != nil {
		return AdminConfig{}, err
	}
	cfg.AuthKeyPepper = pepper
	return cfg, nil
}

func validateCommon(appEnv, logLevel, logFormat, apiKeyEnv string) error {
	switch appEnv {
	case "local", "test", "staging", "production":
	default:
		return errors.New("config: APP_ENV must be one of local, test, staging, production")
	}
	switch logLevel {
	case "debug", "info", "warn", "error":
	default:
		return errors.New("config: LOG_LEVEL must be one of debug, info, warn, error")
	}
	if logFormat != "json" {
		return errors.New("config: LOG_FORMAT must be json")
	}
	if apiKeyEnv != "test" && apiKeyEnv != "live" {
		return errors.New("config: API_KEY_ENVIRONMENT must be test or live")
	}
	return nil
}

// DecodePepperB64 decodes and validates AUTH_KEY_PEPPER_B64 without leaking its value on error.
func DecodePepperB64(raw string) ([]byte, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, errors.New("config: AUTH_KEY_PEPPER_B64 is required")
	}
	decoded, err := base64.StdEncoding.DecodeString(trimmed)
	if err != nil {
		return nil, errors.New("config: AUTH_KEY_PEPPER_B64 must be valid base64")
	}
	if len(decoded) < 32 {
		return nil, errors.New("config: AUTH_KEY_PEPPER_B64 must decode to at least 32 bytes")
	}
	return decoded, nil
}

func getString(lookup func(string) (string, bool), key, def string) string {
	v, ok := lookup(key)
	if !ok || strings.TrimSpace(v) == "" {
		return def
	}
	return strings.TrimSpace(v)
}

func getBool(lookup func(string) (string, bool), key string, def bool) (bool, error) {
	v, ok := lookup(key)
	if !ok || strings.TrimSpace(v) == "" {
		return def, nil
	}
	b, err := strconv.ParseBool(strings.TrimSpace(v))
	if err != nil {
		return false, fmt.Errorf("config: %s must be a boolean", key)
	}
	return b, nil
}

func getPositiveInt(lookup func(string) (string, bool), key string, def int) (int, error) {
	v, ok := lookup(key)
	if !ok || strings.TrimSpace(v) == "" {
		return def, nil
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("config: %s must be a positive integer", key)
	}
	return n, nil
}

func getPositiveDuration(lookup func(string) (string, bool), key string, def time.Duration) (time.Duration, error) {
	v, ok := lookup(key)
	if !ok || strings.TrimSpace(v) == "" {
		return def, nil
	}
	d, err := time.ParseDuration(strings.TrimSpace(v))
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("config: %s must be a positive duration", key)
	}
	return d, nil
}
