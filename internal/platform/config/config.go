package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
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
	JobMaxPayloadBytes   int
}

// LoadAPIFromEnv loads and validates APIConfig from process environment variables.
func LoadAPIFromEnv() (APIConfig, error) {
	return LoadAPI(os.LookupEnv)
}

// LoadAPI loads and validates APIConfig using a custom lookup function.
// Validation errors never include raw values of secret variables.
func LoadAPI(lookup func(string) (string, bool)) (APIConfig, error) {
	cfg := APIConfig{
		AppEnv:               getString(lookup, "APP_ENV", "local"),
		AppName:              getString(lookup, "APP_NAME", "antriaga"),
		Version:              getString(lookup, "APP_VERSION", "dev"),
		HTTPAddr:             getString(lookup, "HTTP_ADDR", ":8080"),
		LogLevel:             strings.ToLower(getString(lookup, "LOG_LEVEL", "info")),
		LogFormat:            strings.ToLower(getString(lookup, "LOG_FORMAT", "json")),
		LogMaxMessageBytes:   4096,
		JobMaxPayloadBytes:   262144,
		EnableSwagger:        false,
		LogIncludeSource:     false,
		LogAccessHealthcheck: false,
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
	if cfg.JobMaxPayloadBytes, err = getPositiveInt(lookup, "JOB_MAX_PAYLOAD_BYTES", 262144); err != nil {
		return APIConfig{}, err
	}

	switch cfg.AppEnv {
	case "local", "test", "staging", "production":
	default:
		return APIConfig{}, errors.New("config: APP_ENV must be one of local, test, staging, production")
	}

	if strings.TrimSpace(cfg.HTTPAddr) == "" {
		return APIConfig{}, errors.New("config: HTTP_ADDR must not be empty")
	}

	switch cfg.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		return APIConfig{}, errors.New("config: LOG_LEVEL must be one of debug, info, warn, error")
	}

	if cfg.LogFormat != "json" {
		return APIConfig{}, errors.New("config: LOG_FORMAT must be json")
	}

	// Validate pepper format if provided (required in Task 5/6 when auth is wired).
	if rawPepper, ok := lookup("AUTH_KEY_PEPPER_B64"); ok && strings.TrimSpace(rawPepper) != "" {
		if _, err := DecodePepperB64(rawPepper); err != nil {
			return APIConfig{}, err
		}
	}

	return cfg, nil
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
