package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/lathief/Antriaga/internal/application/ports"
	"github.com/lathief/Antriaga/internal/domain"
)

// EmailHandler delivers email.send (v1) jobs to the server-configured mock mailer (§10.1, §10.2).
type EmailHandler struct {
	baseURL    string
	httpClient *http.Client
}

// NewEmailHandler creates an EmailHandler targeting baseURL (server-configured allowlist, preventing SSRF).
func NewEmailHandler(baseURL string, httpClient *http.Client) *EmailHandler {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}
	return &EmailHandler{
		baseURL:    strings.TrimRight(baseURL, "/"),
		httpClient: httpClient,
	}
}

type emailPayloadV1 struct {
	To       string `json:"to"`
	Subject  string `json:"subject"`
	Template string `json:"template"`
}

func (h *EmailHandler) Execute(ctx context.Context, exec ports.JobExecution) ([]byte, error) {
	var p emailPayloadV1
	dec := json.NewDecoder(bytes.NewReader(exec.Payload))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil || strings.TrimSpace(p.To) == "" || strings.TrimSpace(p.Subject) == "" || strings.TrimSpace(p.Template) == "" {
		return nil, &domain.ExecutionError{
			Code:       "INVALID_PAYLOAD",
			Retryable:  false,
			SafeReason: "invalid email.send payload schema",
			Cause:      err,
		}
	}

	reqBody, err := json.Marshal(p)
	if err != nil {
		return nil, &domain.ExecutionError{
			Code:       "INVALID_PAYLOAD",
			Retryable:  false,
			SafeReason: "failed to encode email payload",
			Cause:      err,
		}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.baseURL+"/send", bytes.NewReader(reqBody))
	if err != nil {
		return nil, &domain.ExecutionError{
			Code:       "MAILER_REQUEST_ERROR",
			Retryable:  false,
			SafeReason: "failed to construct mailer request",
			Cause:      err,
		}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", exec.IdempotencyKey)
	req.Header.Set("X-Antriaga-Job-ID", exec.JobID)
	req.Header.Set("X-Antriaga-Attempt", strconv.Itoa(exec.AttemptNumber))

	resp, err := h.httpClient.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, &domain.ExecutionError{
				Code:       "UPSTREAM_TIMEOUT",
				Retryable:  true,
				SafeReason: "mock mailer request timed out",
				Cause:      err,
			}
		}
		return nil, &domain.ExecutionError{
			Code:       "UPSTREAM_UNAVAILABLE",
			Retryable:  true,
			SafeReason: "mock mailer network error",
			Cause:      err,
		}
	}
	defer func() { _ = resp.Body.Close() }()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))

	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusAccepted {
		var providerResp struct {
			MessageID    string `json:"message_id"`
			Deduplicated bool   `json:"deduplicated"`
		}
		_ = json.Unmarshal(body, &providerResp)
		res, _ := json.Marshal(map[string]any{
			"provider":     "mock-mailer",
			"status":       "sent",
			"http_status":  resp.StatusCode,
			"message_id":   providerResp.MessageID,
			"deduplicated": providerResp.Deduplicated,
		})
		return res, nil
	}

	return nil, classifyHTTPStatusError("mock mailer", resp.StatusCode, resp.Header.Get("Retry-After"))
}

func classifyHTTPStatusError(provider string, statusCode int, retryAfterHeader string) *domain.ExecutionError {
	if statusCode == http.StatusTooManyRequests {
		var retryAfter time.Duration
		if secs, err := strconv.Atoi(strings.TrimSpace(retryAfterHeader)); err == nil && secs > 0 {
			retryAfter = time.Duration(secs) * time.Second
		}
		return &domain.ExecutionError{
			Code:       "UPSTREAM_RATE_LIMITED",
			Retryable:  true,
			RetryAfter: retryAfter,
			SafeReason: provider + " returned HTTP 429",
		}
	}
	if statusCode >= 500 && statusCode <= 599 {
		return &domain.ExecutionError{
			Code:       "UPSTREAM_UNAVAILABLE",
			Retryable:  true,
			SafeReason: provider + " returned HTTP " + strconv.Itoa(statusCode),
		}
	}
	return &domain.ExecutionError{
		Code:       "UPSTREAM_REJECTED",
		Retryable:  false,
		SafeReason: provider + " rejected request with HTTP " + strconv.Itoa(statusCode),
	}
}
