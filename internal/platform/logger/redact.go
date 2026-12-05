package logger

import (
	"log/slog"
	"strings"
)

const redactedValue = "[REDACTED]"

var sensitiveKeyFragments = []string{
	"authorization",
	"x-api-key",
	"api_key",
	"password",
	"secret",
	"token",
	"idempotency_key",
	"request_body",
	"dsn",
	"email",
	"signature",
	"pepper",
	"payload",
}

func isSensitiveKey(key string) bool {
	lower := strings.ToLower(strings.TrimSpace(key))
	// Allow non-secret identifier keys such as api_key_id.
	if lower == "api_key_id" || lower == "payload_version" {
		return false
	}
	for _, frag := range sensitiveKeyFragments {
		if strings.Contains(lower, frag) {
			return true
		}
	}
	return false
}

func replaceAttr(maxBytes int) func([]string, slog.Attr) slog.Attr {
	return func(_ []string, a slog.Attr) slog.Attr {
		if isSensitiveKey(a.Key) {
			return slog.String(a.Key, redactedValue)
		}
		if maxBytes > 0 && a.Value.Kind() == slog.KindString {
			s := a.Value.String()
			if len(s) > maxBytes {
				const suffix = "...[truncated]"
				if maxBytes <= len(suffix) {
					return slog.String(a.Key, s[:maxBytes])
				}
				return slog.String(a.Key, s[:maxBytes-len(suffix)]+suffix)
			}
		}
		return a
	}
}
