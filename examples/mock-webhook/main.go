package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

type deliveryRecord struct {
	DeliveryID   string `json:"delivery_id"`
	JobID        string `json:"job_id"`
	ReceivedAt   string `json:"received_at"`
	Timestamp    string `json:"timestamp"`
	RawBody      string `json:"raw_body"`
	DeliveryHits int    `json:"delivery_hits"`
}

func verifySignature(secret, timestamp string, rawBody []byte, provided string) bool {
	if secret == "" || timestamp == "" || !strings.HasPrefix(provided, "v1=") {
		return false
	}
	if _, err := strconv.ParseInt(timestamp, 10, 64); err != nil {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(timestamp))
	_, _ = mac.Write([]byte("."))
	_, _ = mac.Write(rawBody)
	expected := "v1=" + hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(provided), []byte(expected))
}

func main() {
	addr := os.Getenv("HTTP_ADDR")
	if addr == "" {
		addr = ":8080"
	}
	signingSecret := strings.TrimSpace(os.Getenv("MOCK_WEBHOOK_SIGNING_SECRET"))
	if signingSecret == "" {
		fmt.Fprintln(os.Stderr, "mock-webhook error: MOCK_WEBHOOK_SIGNING_SECRET is required")
		os.Exit(1)
	}

	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})).With(
		"service", "antriaga",
		"component", "mock-webhook",
	)

	var (
		mu         sync.Mutex
		deliveries = make(map[string]*deliveryRecord)
		seq        atomic.Int64
	)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})
	mux.HandleFunc("GET /deliveries", func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		list := make([]deliveryRecord, 0, len(deliveries))
		for _, rec := range deliveries {
			list = append(list, *rec)
		}
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": list})
	})
	mux.HandleFunc("POST /webhook", func(w http.ResponseWriter, r *http.Request) {
		rawBody, err := io.ReadAll(io.LimitReader(r.Body, 512*1024))
		if err != nil {
			http.Error(w, `{"error":"read_failed"}`, http.StatusBadRequest)
			return
		}

		ts := strings.TrimSpace(r.Header.Get("X-Antriaga-Timestamp"))
		sig := strings.TrimSpace(r.Header.Get("X-Antriaga-Signature"))
		if !verifySignature(signingSecret, ts, rawBody, sig) {
			log.Warn("webhook signature verification failed",
				slog.String("job_id", r.Header.Get("X-Antriaga-Job-ID")),
			)
			http.Error(w, `{"error":"invalid_signature"}`, http.StatusUnauthorized)
			return
		}

		var peek struct {
			Event string `json:"event"`
		}
		if err := json.Unmarshal(rawBody, &peek); err != nil {
			http.Error(w, `{"error":"invalid_json"}`, http.StatusBadRequest)
			return
		}

		// Deterministic fault modes for demo & verification (§10.1).
		switch peek.Event {
		case "force.400":
			http.Error(w, `{"error":"bad_request"}`, http.StatusBadRequest)
			return
		case "force.429":
			w.Header().Set("Retry-After", "2")
			http.Error(w, `{"error":"rate_limited"}`, http.StatusTooManyRequests)
			return
		case "force.503":
			http.Error(w, `{"error":"service_unavailable"}`, http.StatusServiceUnavailable)
			return
		}

		idempKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
		if idempKey == "" {
			idempKey = fmt.Sprintf("anon-%d", seq.Add(1))
		}

		mu.Lock()
		rec, dup := deliveries[idempKey]
		if !dup {
			rec = &deliveryRecord{
				DeliveryID:   fmt.Sprintf("wh-%d", seq.Add(1)),
				JobID:        r.Header.Get("X-Antriaga-Job-ID"),
				ReceivedAt:   time.Now().UTC().Format(time.RFC3339Nano),
				Timestamp:    ts,
				RawBody:      string(rawBody),
				DeliveryHits: 1,
			}
			deliveries[idempKey] = rec
		} else {
			rec.DeliveryHits++
		}
		deliveryID := rec.DeliveryID
		mu.Unlock()

		log.Info("mock webhook delivered",
			slog.String("delivery_id", deliveryID),
			slog.String("job_id", r.Header.Get("X-Antriaga-Job-ID")),
			slog.Bool("deduplicated", dup),
		)

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status":       "delivered",
			"delivery_id":  deliveryID,
			"deduplicated": dup,
		})
	})

	srv := &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		log.Info("mock-webhook starting", slog.String("http_addr", addr))
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			fmt.Fprintf(os.Stderr, "mock-webhook error: %v\n", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
}
