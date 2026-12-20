# Pemantauan, log, dan peringatan

Antriaga mencetak JSON structured logs dengan `log/slog`, sehingga `job_id` bisa ditelusuri lintas `api`, `worker`, `maintenance` (`dispatcher`, `scheduler`, `reaper`, `reconciler`), dan `admin` (ke `stderr`). Logs membantu diagnosis; **MySQL tetap source of truth** untuk job status dan attempts.

## Job-level logging

Setiap log otomatis menyertakan field dasar `service`, `component`, `environment`, `version`, dan `instance_id` ([`logger.go`](../../internal/platform/logger/logger.go)), ditambah field kontekstual per event seperti `event`, `request_id`, `client_id`, `job_id`, `queue`, `job_type`/`type`, `attempt_number`, `worker_id` (pada `component.*` & `job.claimed`), `error_code`, `error_kind`, `retry_delay_ms`, `next_run_at`, dan `duration_ms`.

**Contoh `job.retry_scheduled` dari worker:**

```json
{
  "level": "WARN",
  "event": "job.retry_scheduled",
  "component": "worker",
  "instance_id": "worker-019a9e11",
  "job_id": "019a9e11-330b-7e1e-bb8a-119511778801",
  "queue": "email",
  "job_type": "email.send",
  "attempt_number": 2,
  "error_code": "UPSTREAM_UNAVAILABLE",
  "error_kind": "retryable",
  "retry_delay_ms": 10000,
  "next_run_at": "2026-11-18T05:00:10Z"
}
```

Redaksi otomatis di [`redact.go`](../../internal/platform/logger/redact.go) menyamarkan nilai atribut yang namanya mengandung substring sensitif (`authorization`, `x-api-key`, `api_key`, `password`, `secret`, `token`, `idempotency_key`, `request_body`, `dsn`, `email`, `signature`, `pepper`, `payload` — kecuali allowlist `api_key_id` dan `payload_version`) serta memotong string melebihi `LOG_MAX_MESSAGE_BYTES` (default `4096` byte) dengan `...[truncated]`. Tetap hindari memasukkan raw API key, digest, atau full external response ke log.

## Follow one job di Docker Compose (local demo)

```bash
docker compose -f deployments/docker-compose.yml logs --no-log-prefix \
  api worker maintenance \
  | jq -c 'select(.job_id == "<JOB_ID>") | {time,component,event,job_id,attempt_number,error_code}'
```

Perintah mengasumsikan `jq` tersedia dan semua service menulis JSONL tanpa non-JSON; bila tidak, filter per-service. Service Compose adalah `api`, `worker`, dan `maintenance`. Nilai `component` di log mencakup `api`, `worker`, `maintenance`, `dispatcher`, `scheduler`, `reaper`, `reconciler`, dan `admin` (`stderr`). Pada production gunakan log backend terpusat.

## Metrics aktual (`internal/platform/metrics/metrics.go`)

| Metric | Tipe & Label | Proses & Port | Makna |
|---|---|---|---|
| `antriaga_jobs_created_total` | Counter `{type, queue}` | `api` (`:8080`) | Job diterima |
| `antriaga_api_rejected_total` | Counter `{reason}` | `api` (`:8080`) | Request ditolak (rate limit/backpressure/validasi) |
| `antriaga_api_auth_failed_total` | Counter `{reason}` | `api` (`:8080`) | Penolakan autentikasi/otorisasi API (`missing_key`, `duplicate_key`, `invalid_key_length`, `invalid_key`, `backend_unavailable`, `insufficient_scope`) |
| `antriaga_outbox_pending` | Gauge `{queue}` | `maintenance` (`:9100`) | Jumlah event outbox pending per queue |
| `antriaga_outbox_oldest_pending_seconds` | Gauge `{queue}` | `maintenance` (`:9100`) | Usia event outbox pending tertua |
| `antriaga_queue_depth` | Gauge `{queue}` | `maintenance` (`:9100`) | Panjang stream Redis (`XLEN`) per queue |
| `antriaga_redis_publish_errors_total` | Counter | `maintenance` (`:9100`) | Kegagalan publish `XADD` ke Redis |
| `antriaga_pel_undecodable` | Counter `{queue}` | `maintenance` & `worker` (`:9100`) | Pesan PEL rusak/tidak terbaca |
| `antriaga_jobs_completed_total` | Counter `{type, queue}` | `worker` (`:9100`) | Job selesai sukses |
| `antriaga_jobs_dead_total` | Counter `{type, queue}` | `worker` (`:9100`) | Job masuk status `dead` |
| `antriaga_jobs_retried_total` | Counter `{type, queue}` | `worker` (`:9100`) | Percobaan ulang handler dijadwalkan |
| `antriaga_worker_inflight` | Gauge `{queue}` | `worker` (`:9100`) | Job sedang dieksekusi |
| `antriaga_worker_available_slots` | Gauge | `worker` (`:9100`) | Slot concurrency global tersisa per worker |
| `antriaga_worker_lease_lost_total` | Counter `{queue}` | `worker` (`:9100`) | Worker kehilangan lease saat heartbeat/finalisasi |
| `antriaga_redis_ack_errors_total` | Counter `{queue}` | `worker` (`:9100`) | Kegagalan `XACK` setelah commit DB |
| `antriaga_db_commit_errors_total` | Counter `{component}` | `worker` (`:9100`) | Kegagalan commit DB pada jalur eksekusi |

*(Metrik lanjutan seperti `antriaga_oldest_queued_job_seconds`, histogram durasi/queue-wait, dan `active_workers` belum diimplementasikan di Core MVP.)* Hindari `job_id`, `client_id`, atau API key sebagai metric label untuk mencegah high cardinality dan kebocoran data.

## Endpoint metrics dan health per proses

- **`api`** (`HTTP_ADDR`, default `:8080`): melayani `/metrics`, `/health/live`, dan `/health/ready`.
- **`maintenance` dan `worker`** (`METRICS_ADDR`, default `:9100`; dipetakan di Compose ke `:9101` untuk `maintenance` dan `:9102-9110` untuk `worker`): melayani `/metrics`, `/health/live`, dan `/health/ready` (memeriksa koneksi MySQL, Redis, serta status draining; mengembalikan `503` bila salah satu tidak sehat). Batasi port ops ke jaringan internal saja.

## Alert rules & dashboard di repositori

Aturan alert dan dashboard sudah tersedia sebagai berkas dan terhubung ke profil Compose `obs` (`docker compose -f deployments/docker-compose.yml --profile obs up -d`):

- **Prometheus config:** [`deployments/prometheus/prometheus.yml`](../../deployments/prometheus/prometheus.yml) (scrape `api:8080`, `maintenance:9100`, `worker:9100` setiap 5 detik; UI `:9090`).
- **Alert rules:** [`deployments/prometheus/alerts.yml`](../../deployments/prometheus/alerts.yml) — 5 aturan aktif:
  1. `AntriagaOutboxOldestPendingHigh`: `antriaga_outbox_oldest_pending_seconds > 30` selama `30s`
  2. `AntriagaWorkerLeaseLostDetected`: kenaikan `antriaga_worker_lease_lost_total`
  3. `AntriagaPELUndecodableDetected`: kenaikan `antriaga_pel_undecodable`
  4. `AntriagaQueueDepthHigh`: `antriaga_queue_depth > 5000` selama `2m`
  5. `AntriagaRedisPublishErrors`: kenaikan `antriaga_redis_publish_errors_total`
- **Grafana dashboard:** [`deployments/grafana/dashboards/antriaga-overview.json`](../../deployments/grafana/dashboards/antriaga-overview.json) (5 panel, provisioned otomatis lewat `deployments/grafana/provisioning/`; UI `:3000`).

*(Alert tambahan seperti queue wait > 10m, dead-job rate, ACK error, atau probe readiness dapat ditambahkan di `alerts.yml` setelah profil produksi ditetapkan.)*

## Lihat job history

Pemakai dapat memakai `GET /api/v1/jobs/:id` dan `GET /api/v1/jobs/:id/attempts`. Endpoint durable event timeline `/events` **baru P2**; gunakan logs per job sebagai sumber investigasi operasional sementara, bukan audit durable.

Lihat [Tracking Jobs](../guides/tracking-jobs.md) dan [Troubleshooting](troubleshooting.md).

[Kembali ke indeks dokumentasi](../README.md)
