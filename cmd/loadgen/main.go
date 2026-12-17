package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	_ "github.com/go-sql-driver/mysql"
)

func main() {
	mode := flag.String("mode", "antriaga", "Benchmark mode: antriaga or mysql-only")
	apiURL := flag.String("api", "http://127.0.0.1:8080", "Antriaga API base URL")
	apiKey := flag.String("api-key", "", "Antriaga Bearer API key")
	dsn := flag.String("dsn", "antriaga:local-password@tcp(127.0.0.1:3306)/antriaga?parseTime=true&loc=UTC", "MySQL DSN")
	jobs := flag.Int("jobs", 200, "Total jobs to submit and drain")
	concurrency := flag.Int("concurrency", 20, "Submit concurrency (antriaga) or worker count (mysql-only)")
	flag.Parse()

	ctx := context.Background()
	switch *mode {
	case "antriaga":
		if *apiKey == "" {
			fmt.Fprintln(os.Stderr, "--api-key is required in antriaga mode")
			os.Exit(1)
		}
		if err := runAntriagaBench(ctx, *apiURL, *apiKey, *dsn, *jobs, *concurrency); err != nil {
			fmt.Fprintf(os.Stderr, "benchmark failed: %v\n", err)
			os.Exit(1)
		}
	case "mysql-only":
		if err := runMySQLOnlyBench(ctx, *dsn, *jobs, *concurrency); err != nil {
			fmt.Fprintf(os.Stderr, "mysql-only benchmark failed: %v\n", err)
			os.Exit(1)
		}
	default:
		fmt.Fprintf(os.Stderr, "unknown mode: %s\n", *mode)
		os.Exit(1)
	}
}

func runAntriagaBench(ctx context.Context, apiURL, apiKey, dsn string, totalJobs, conc int) error {
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	tag := fmt.Sprintf("bench-%d", time.Now().UnixNano())
	client := &http.Client{Timeout: 10 * time.Second}
	var submitted atomic.Int64
	var submitErrs atomic.Int64

	jobIDs := make([]string, totalJobs)
	var mu sync.Mutex
	var idx int

	start := time.Now()
	var wg sync.WaitGroup
	for w := 0; w < conc; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				mu.Lock()
				i := idx
				idx++
				mu.Unlock()
				if i >= totalJobs {
					return
				}
				payload := map[string]any{
					"type":            "email.send",
					"payload_version": 1,
					"payload": map[string]any{
						"to":       "bench@example.com",
						"template": "welcome",
						"subject":  "Bench",
					},
				}
				raw, _ := json.Marshal(payload)
				req, _ := http.NewRequestWithContext(ctx, http.MethodPost, apiURL+"/api/v1/jobs", bytes.NewReader(raw))
				req.Header.Set("X-API-Key", apiKey)
				req.Header.Set("Idempotency-Key", fmt.Sprintf("%s-%d", tag, i))
				req.Header.Set("Content-Type", "application/json")
				resp, rErr := client.Do(req)
				if rErr != nil {
					submitErrs.Add(1)
					continue
				}
				body, _ := io.ReadAll(resp.Body)
				_ = resp.Body.Close()
				if resp.StatusCode != http.StatusAccepted {
					submitErrs.Add(1)
					continue
				}
				var parsed struct {
					Data struct {
						ID string `json:"id"`
					} `json:"data"`
				}
				if err := json.Unmarshal(body, &parsed); err == nil && parsed.Data.ID != "" {
					jobIDs[i] = parsed.Data.ID
					submitted.Add(1)
				}
			}
		}()
	}
	wg.Wait()
	submitDur := time.Since(start)

	if submitErrs.Load() > 0 {
		return fmt.Errorf("submit errors: %d", submitErrs.Load())
	}

	// Poll until all submitted jobs complete.
	likePattern := tag + "-%"
	for {
		var completed int
		err := db.QueryRowContext(ctx, `
			SELECT COUNT(*) FROM jobs
			WHERE idempotency_key LIKE ? AND status = 'completed'`,
			likePattern,
		).Scan(&completed)
		if err != nil {
			return err
		}
		if completed >= int(submitted.Load()) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	totalDur := time.Since(start)

	rows, err := db.QueryContext(ctx, `
		SELECT
			TIMESTAMPDIFF(MICROSECOND, created_at, started_at) / 1000.0 AS queue_wait_ms,
			TIMESTAMPDIFF(MICROSECOND, created_at, completed_at) / 1000.0 AS e2e_ms
		FROM jobs
		WHERE idempotency_key LIKE ? AND status = 'completed'`,
		likePattern,
	)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()

	var waits, e2es []float64
	for rows.Next() {
		var w, e float64
		if err := rows.Scan(&w, &e); err != nil {
			return err
		}
		waits = append(waits, w)
		e2es = append(e2es, e)
	}

	var dupCount int
	if err := db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM (
			SELECT j.id FROM jobs j
			JOIN job_attempts a ON a.job_id = j.id
			WHERE j.idempotency_key LIKE ? AND a.status = 'completed'
			GROUP BY j.id HAVING COUNT(*) > 1
		) d`, likePattern).Scan(&dupCount); err != nil {
		return err
	}

	fmt.Printf("MODE=antriaga jobs=%d concurrency=%d submit_s=%.2f total_s=%.2f throughput_jps=%.2f p50_wait_ms=%.2f p95_wait_ms=%.2f p95_e2e_ms=%.2f dup_completed=%d\n",
		submitted.Load(), conc, submitDur.Seconds(), totalDur.Seconds(),
		float64(submitted.Load())/totalDur.Seconds(),
		percentile(waits, 50), percentile(waits, 95), percentile(e2es, 95), dupCount,
	)
	return nil
}

func runMySQLOnlyBench(ctx context.Context, dsn string, totalJobs, workers int) error {
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	if _, err := db.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS bench_mysql_queue (
			id BIGINT AUTO_INCREMENT PRIMARY KEY,
			status VARCHAR(16) NOT NULL DEFAULT 'queued',
			created_at DATETIME(3) NOT NULL,
			started_at DATETIME(3) NULL,
			completed_at DATETIME(3) NULL,
			KEY idx_status_id (status, id)
		) ENGINE=InnoDB`); err != nil {
		return err
	}
	defer func() { _, _ = db.ExecContext(context.Background(), `DROP TABLE IF EXISTS bench_mysql_queue`) }()
	if _, err := db.ExecContext(ctx, `TRUNCATE TABLE bench_mysql_queue`); err != nil {
		return err
	}

	start := time.Now()
	for i := 0; i < totalJobs; i++ {
		if _, err := db.ExecContext(ctx, `INSERT INTO bench_mysql_queue (status, created_at) VALUES ('queued', UTC_TIMESTAMP(3))`); err != nil {
			return err
		}
	}

	var doneCount atomic.Int64
	var pollQueries atomic.Int64
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for doneCount.Load() < int64(totalJobs) {
				pollQueries.Add(1)
				tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
				if err != nil {
					continue
				}
				var id int64
				err = tx.QueryRowContext(ctx, `SELECT id FROM bench_mysql_queue WHERE status = 'queued' ORDER BY id LIMIT 1 FOR UPDATE SKIP LOCKED`).Scan(&id)
				if err != nil {
					_ = tx.Rollback()
					time.Sleep(5 * time.Millisecond)
					continue
				}
				_, _ = tx.ExecContext(ctx, `UPDATE bench_mysql_queue SET status = 'processing', started_at = UTC_TIMESTAMP(3) WHERE id = ?`, id)
				_ = tx.Commit()

				_, _ = db.ExecContext(ctx, `UPDATE bench_mysql_queue SET status = 'completed', completed_at = UTC_TIMESTAMP(3) WHERE id = ?`, id)
				doneCount.Add(1)
			}
		}()
	}
	wg.Wait()
	totalDur := time.Since(start)

	rows, err := db.QueryContext(ctx, `SELECT TIMESTAMPDIFF(MICROSECOND, created_at, started_at) / 1000.0 FROM bench_mysql_queue`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	var waits []float64
	for rows.Next() {
		var w float64
		if err := rows.Scan(&w); err == nil {
			waits = append(waits, w)
		}
	}

	fmt.Printf("MODE=mysql-only jobs=%d workers=%d total_s=%.2f throughput_jps=%.2f p50_wait_ms=%.2f p95_wait_ms=%.2f poll_queries=%d\n",
		totalJobs, workers, totalDur.Seconds(), float64(totalJobs)/totalDur.Seconds(),
		percentile(waits, 50), percentile(waits, 95), pollQueries.Load(),
	)
	return nil
}

func percentile(vals []float64, p float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	cp := slices.Clone(vals)
	slices.Sort(cp)
	idx := int((p / 100.0) * float64(len(cp)-1))
	if idx < 0 {
		idx = 0
	}
	if idx >= len(cp) {
		idx = len(cp) - 1
	}
	return cp[idx]
}
