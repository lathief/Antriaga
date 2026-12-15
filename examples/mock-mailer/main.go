package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

type emailRequest struct {
	To       string `json:"to"`
	Subject  string `json:"subject"`
	Template string `json:"template"`
}

type sentRecord struct {
	MessageID  string `json:"message_id"`
	ReceivedAt string `json:"received_at"`
	Template   string `json:"template"`
}

func main() {
	addr := os.Getenv("HTTP_ADDR")
	if addr == "" {
		addr = ":8080"
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})).With(
		"service", "antriaga",
		"component", "mock-mailer",
	)

	var (
		mu      sync.Mutex
		records = make(map[string]sentRecord)
		seq     atomic.Int64
	)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})
	mux.HandleFunc("GET /stats", func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		uniqueCount := len(records)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"unique_sent": uniqueCount,
		})
	})
	mux.HandleFunc("POST /send", func(w http.ResponseWriter, r *http.Request) {
		var req emailRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&req); err != nil {
			http.Error(w, `{"error":"invalid_json"}`, http.StatusBadRequest)
			return
		}
		if strings.TrimSpace(req.To) == "" || strings.TrimSpace(req.Subject) == "" || strings.TrimSpace(req.Template) == "" {
			http.Error(w, `{"error":"missing_fields"}`, http.StatusBadRequest)
			return
		}

		// Deterministic fault modes for demo & verification (§10.1).
		switch req.Template {
		case "force_400":
			http.Error(w, `{"error":"bad_request"}`, http.StatusBadRequest)
			return
		case "force_429":
			w.Header().Set("Retry-After", "2")
			http.Error(w, `{"error":"rate_limited"}`, http.StatusTooManyRequests)
			return
		case "force_503":
			http.Error(w, `{"error":"service_unavailable"}`, http.StatusServiceUnavailable)
			return
		case "slow":
			select {
			case <-time.After(3 * time.Second):
			case <-r.Context().Done():
				return
			}
		}

		idempKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
		if idempKey == "" {
			idempKey = fmt.Sprintf("anon-%d", seq.Add(1))
		}

		mu.Lock()
		existing, dup := records[idempKey]
		if !dup {
			existing = sentRecord{
				MessageID:  fmt.Sprintf("mail-%d", seq.Add(1)),
				ReceivedAt: time.Now().UTC().Format(time.RFC3339Nano),
				Template:   req.Template,
			}
			records[idempKey] = existing
		}
		mu.Unlock()

		log.Info("mock email accepted",
			slog.String("message_id", existing.MessageID),
			slog.String("job_id", r.Header.Get("X-Antriaga-Job-ID")),
			slog.Bool("deduplicated", dup),
		)

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status":       "sent",
			"message_id":   existing.MessageID,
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
		log.Info("mock-mailer starting", slog.String("http_addr", addr))
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			fmt.Fprintf(os.Stderr, "mock-mailer error: %v\n", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
}
