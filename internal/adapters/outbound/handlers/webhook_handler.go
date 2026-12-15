package handlers

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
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

// WebhookHandler delivers webhook.deliver (v1) jobs with HMAC-SHA256 v1 signing
// and raw JSON numeric token preservation (§10.2, verification matrix).
type WebhookHandler struct {
	baseURL       string
	signingSecret string
	httpClient    *http.Client
	now           func() time.Time
}

// NewWebhookHandler creates a WebhookHandler targeting the server-configured baseURL.
func NewWebhookHandler(baseURL, signingSecret string, httpClient *http.Client) *WebhookHandler {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}
	return &WebhookHandler{
		baseURL:       strings.TrimRight(baseURL, "/"),
		signingSecret: signingSecret,
		httpClient:    httpClient,
		now:           func() time.Time { return time.Now().UTC() },
	}
}

type webhookPayloadV1 struct {
	Event       string          `json:"event"`
	ReferenceID string          `json:"reference_id"`
	Data        json.RawMessage `json:"data"`
}

// SignWebhookV1 computes the locked HMAC-SHA256 v1 signature over timestamp + "." + rawBody (§10.2).
func SignWebhookV1(secret, timestamp string, rawBody []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(timestamp))
	_, _ = mac.Write([]byte("."))
	_, _ = mac.Write(rawBody)
	return "v1=" + hex.EncodeToString(mac.Sum(nil))
}

func (h *WebhookHandler) Execute(ctx context.Context, exec ports.JobExecution) ([]byte, error) {
	var p webhookPayloadV1
	dec := json.NewDecoder(bytes.NewReader(exec.Payload))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return nil, &domain.ExecutionError{
			Code:       "INVALID_PAYLOAD",
			Retryable:  false,
			SafeReason: "invalid webhook.deliver payload schema",
			Cause:      err,
		}
	}
	trimmedData := bytes.TrimSpace(p.Data)
	if strings.TrimSpace(p.Event) == "" || strings.TrimSpace(p.ReferenceID) == "" || len(trimmedData) == 0 || trimmedData[0] != '{' {
		return nil, &domain.ExecutionError{
			Code:       "INVALID_PAYLOAD",
			Retryable:  false,
			SafeReason: "webhook.deliver payload missing required fields",
		}
	}

	// Preserve exact JSON tokens in Data via json.RawMessage (no float64 conversion).
	p.Data = trimmedData
	rawBody, err := json.Marshal(p)
	if err != nil {
		return nil, &domain.ExecutionError{
			Code:       "INVALID_PAYLOAD",
			Retryable:  false,
			SafeReason: "failed to encode webhook outbound body",
			Cause:      err,
		}
	}

	timestamp := strconv.FormatInt(h.now().UTC().Unix(), 10)
	signature := SignWebhookV1(h.signingSecret, timestamp, rawBody)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.baseURL+"/webhook", bytes.NewReader(rawBody))
	if err != nil {
		return nil, &domain.ExecutionError{
			Code:       "WEBHOOK_REQUEST_ERROR",
			Retryable:  false,
			SafeReason: "failed to construct webhook request",
			Cause:      err,
		}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", exec.IdempotencyKey)
	req.Header.Set("X-Antriaga-Job-ID", exec.JobID)
	req.Header.Set("X-Antriaga-Attempt", strconv.Itoa(exec.AttemptNumber))
	req.Header.Set("X-Antriaga-Timestamp", timestamp)
	req.Header.Set("X-Antriaga-Signature", signature)

	resp, err := h.httpClient.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, &domain.ExecutionError{
				Code:       "UPSTREAM_TIMEOUT",
				Retryable:  true,
				SafeReason: "mock webhook request timed out",
				Cause:      err,
			}
		}
		return nil, &domain.ExecutionError{
			Code:       "UPSTREAM_UNAVAILABLE",
			Retryable:  true,
			SafeReason: "mock webhook network error",
			Cause:      err,
		}
	}
	defer func() { _ = resp.Body.Close() }()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))

	if resp.StatusCode >= 200 && resp.StatusCode <= 299 {
		var providerResp struct {
			DeliveryID   string `json:"delivery_id"`
			Deduplicated bool   `json:"deduplicated"`
		}
		_ = json.Unmarshal(body, &providerResp)
		res, _ := json.Marshal(map[string]any{
			"provider":     "mock-webhook",
			"status":       "delivered",
			"http_status":  resp.StatusCode,
			"delivery_id":  providerResp.DeliveryID,
			"deduplicated": providerResp.Deduplicated,
		})
		return res, nil
	}

	return nil, classifyHTTPStatusError("mock webhook", resp.StatusCode, resp.Header.Get("Retry-After"))
}
