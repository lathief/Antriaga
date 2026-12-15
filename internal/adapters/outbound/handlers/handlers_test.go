package handlers_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/lathief/Antriaga/internal/adapters/outbound/handlers"
	"github.com/lathief/Antriaga/internal/application/ports"
	"github.com/lathief/Antriaga/internal/domain"
	"github.com/stretchr/testify/require"
)

func TestEmailHandler_StatusMappingAndIdempotencyHeader(t *testing.T) {
	var gotKey string
	var statusToReturn int
	var retryAfter string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get("Idempotency-Key")
		if retryAfter != "" {
			w.Header().Set("Retry-After", retryAfter)
		}
		w.WriteHeader(statusToReturn)
		_, _ = w.Write([]byte(`{"message_id":"msg-1"}`))
	}))
	defer srv.Close()

	h := handlers.NewEmailHandler(srv.URL, srv.Client())
	exec := ports.JobExecution{
		ClientID:       "cli-1",
		JobID:          "job-1",
		AttemptNumber:  1,
		Payload:        []byte(`{"to":"a@example.com","subject":"Hi","template":"welcome"}`),
		IdempotencyKey: "email.send:cli-1:job-1",
	}

	statusToReturn = http.StatusAccepted
	res, err := h.Execute(context.Background(), exec)
	require.NoError(t, err)
	require.Equal(t, "email.send:cli-1:job-1", gotKey)
	require.Contains(t, string(res), `"msg-1"`)

	statusToReturn = http.StatusTooManyRequests
	retryAfter = "12"
	_, err = h.Execute(context.Background(), exec)
	var execErr *domain.ExecutionError
	require.ErrorAs(t, err, &execErr)
	require.True(t, execErr.Retryable)
	require.Equal(t, 12*time.Second, execErr.RetryAfter)

	statusToReturn = http.StatusServiceUnavailable
	retryAfter = ""
	_, err = h.Execute(context.Background(), exec)
	require.ErrorAs(t, err, &execErr)
	require.True(t, execErr.Retryable)

	statusToReturn = http.StatusBadRequest
	_, err = h.Execute(context.Background(), exec)
	require.ErrorAs(t, err, &execErr)
	require.False(t, execErr.Retryable)
}

func TestWebhookHandler_HMACSignatureAndNumericPrecision(t *testing.T) {
	const secret = "webhook-test-signing-secret-123"
	var (
		capturedBody []byte
		capturedTS   string
		capturedSig  string
		capturedKey  string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedBody, _ = io.ReadAll(r.Body)
		capturedTS = r.Header.Get("X-Antriaga-Timestamp")
		capturedSig = r.Header.Get("X-Antriaga-Signature")
		capturedKey = r.Header.Get("Idempotency-Key")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"delivery_id":"del-1"}`))
	}))
	defer srv.Close()

	h := handlers.NewWebhookHandler(srv.URL, secret, srv.Client())
	res, err := h.Execute(context.Background(), ports.JobExecution{
		ClientID:       "cli-1",
		JobID:          "job-num-1",
		AttemptNumber:  1,
		Payload:        []byte(`{"event":"order.completed","reference_id":"ORD-1","data":{"big_id":9007199254740993,"precise":0.123456789012345678901}}`),
		IdempotencyKey: "webhook.deliver:cli-1:job-num-1",
	})
	require.NoError(t, err)
	require.Contains(t, string(res), `"del-1"`)
	require.Equal(t, "webhook.deliver:cli-1:job-num-1", capturedKey)

	// Verify exact JSON numeric tokens survived without float64 rounding (§10.2, verification matrix).
	require.Contains(t, string(capturedBody), "9007199254740993")
	require.Contains(t, string(capturedBody), "0.123456789012345678901")

	// Verify HMAC v1 signature over exact outbound bytes.
	require.NotEmpty(t, capturedTS)
	expectedSig := handlers.SignWebhookV1(secret, capturedTS, capturedBody)
	require.Equal(t, expectedSig, capturedSig)
}
