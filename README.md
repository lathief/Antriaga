# Antriaga

> Distributed Background Job Engine — *Every Job Matters. Every Failure Has a Recovery Path.*

[English Version](README.en.md) | [System Design v4](SYSTEM_DESIGN.md) | [Pembanding & Wawancara](docs/architecture/comparison-and-interview.md) | [Worklog](docs/ai/worklog.md)

Antriaga adalah mesin antrean pekerjaan terdistribusi (*distributed background job engine*) berbasis **Go 1.26 (`go 1.26.12`), Fiber v3, MySQL 8.4 (InnoDB, `database/sql` murni tanpa ORM), dan Redis 7+ Streams**. Proyek ini membuktikan pola keandalan sistem terdistribusi secara terukur: **transactional outbox**, **DB lease + fencing token**, **at-least-once delivery dengan idempotensi**, serta **crash recovery bebas-race** (`XPENDING` → DB preflight → `XCLAIM` → DB recheck pasca-lock).

## Arsitektur Satu Layar

```mermaid
flowchart LR
    Client -->|POST /api/v1/jobs + X-API-Key| API[Fiber API]
    API -->|1 TX: jobs + outbox_events| MySQL[(MySQL 8.4 Source of Truth)]
    Maint[Maintenance Process] -->|Dispatcher: FOR UPDATE SKIP LOCKED| MySQL
    Maint -->|XADD 5-field v1| Redis[(Redis 7 Streams)]
    Maint -->|Scheduler / Reaper / Reconciler| MySQL
    Maint -->|XPENDING / XCLAIM / XRANGE| Redis
    Redis -->|XREADGROUP| Worker[Worker Pool]
    Worker -->|Claim / Heartbeat / Finalize + Fencing| MySQL
    Worker -->|email.send / webhook.deliver| Downstream[Mock Mailer / Webhook HMAC]
```

## Mengapa Antriaga Dibuat & Trade-Off Utama

| Keputusan | Alasan | Konsekuensi / Trade-Off |
|---|---|---|
| **MySQL Outbox + Redis Streams** ([ADR-0001](design/adr/ADR-0001-redis-streams-dengan-mysql-outbox.md)) | State durable & atomic admission di MySQL, push-style `XREADGROUP BLOCK` tanpa DB polling saat idle | Dua sumber state; butuh `dispatcher`, `reaper` PEL, dan `reconciler` `XRANGE` |
| **Pure `database/sql` tanpa GORM** ([ADR-0002](design/adr/ADR-0002-database-sql-murni-tanpa-gorm.md)) | Pola UoW eksplisit, lock ordering (`jobs → job_attempts`), sampling `UTC_TIMESTAMP(3)` setelah lock | Query SQL ditulis manual |
| **At-least-once + Downstream Idempotency** | Crash setelah side-effect sebelum commit/ACK tetap mungkin | Handler & target downstream harus idempoten (HMAC + `Idempotency-Key`) |

## Jalankan dalam Tiga Perintah (Core MVP)

1. Siapkan `.env` dari `.env.example` (isi `AUTH_KEY_PEPPER_B64` dan `MOCK_WEBHOOK_SIGNING_SECRET` acak), lalu nyalakan stack:
   ```bash
   make up
   ```
2. Buat client demo & API key lokal:
   ```bash
   make seed
   ```
3. Kirim job `email.send` atau `webhook.deliver` dan cek status hingga `completed`:
   ```bash
   curl -X POST http://localhost:8080/api/v1/jobs \
     -H "X-API-Key: <ANTRIAGA_API_KEY>" \
     -H "Idempotency-Key: demo-1" \
     -H "Content-Type: application/json" \
     -d '{"type":"email.send","payload_version":1,"payload":{"to":"user@example.com","template":"welcome","subject":"Hi"}}'
   ```

Atau jalankan skrip verifikasi otomatis di Windows PowerShell:
- **Smoke E2E:** `powershell -ExecutionPolicy Bypass -File scripts/smoke-m2.ps1 -Teardown`
- **Crash Recovery Demo (1 perintah):** `powershell -ExecutionPolicy Bypass -File scripts/demo-crash.ps1 -Teardown`
- **Benchmark + MySQL-only Baseline:** `powershell -ExecutionPolicy Bypass -File scripts/bench.ps1 -Jobs 200 -Teardown`
- **Observability Stack (Prometheus + Grafana):** `docker compose -f deployments/docker-compose.yml --profile obs up -d`

## Bukti Demo & Hasil Ukur Nyata

Diukur pada Docker Desktop lokal (Windows, 7.7 GB RAM, MySQL 8.4 `READ COMMITTED`, Redis 7 AOF `noeviction`):

- **Crash Recovery Demo (`scripts/demo-crash.ps1 -Teardown`):** 2 worker, 12 job `webhook.deliver`, 1 worker di-`SIGKILL` di tengah eksekusi → **12/12 `completed`, 0 job hilang**.
- **Race-Injection & Integration Suite (`tests/integration/...`):** seluruh skenario M1–M3 (termasuk lease expiry pasca-lock, reaper konkuren, `queued` PEL tanpa increment `attempts`, `retrying` ACK gagal, `reconciler` `XRANGE`, dan `NOGROUP` konkuren) **LULUS** di MySQL 8.4 + Redis 7 Testcontainers.
- **Benchmark 200 Job (`cmd/loadgen`):**
  - **Antriaga (1 worker):** `33.35 job/s`, `p50_wait=1409 ms`, `p95_wait=1888 ms`, `p95_e2e=1917 ms`, `dup_completed=0`.
  - **Antriaga (5 worker, 1 host laptop):** `18.71 job/s`, `p95_wait=3438 ms`, `dup_completed=0` (kontensi CPU & MySQL antar 5 container worker + API di satu host).
  - **MySQL-only `SKIP LOCKED` (1 vs 5 worker):** `29.44 job/s` (`p95_wait=5310 ms`, `200` poll queries) / `82.92 job/s` (`p95_wait=1181 ms`, `207` poll queries). Detail analisis ada di [Pembanding & Wawancara](docs/architecture/comparison-and-interview.md).
- **Backup & Restore MySQL (`scripts/backup-restore-test.ps1`):** `clients=1`, `api_keys=3`, `jobs=427`, `job_attempts=427`, `outbox_events=427` cocok 100% pasca-restore (`dump=0.73s`, `restore/RTO=1.50s`, RPO bergantung pada interval snapshot/binlog).

## Cakupan MVP & Status

| Fitur | Status |
|---|---|
| `email.send` (v1), `webhook.deliver` (v1 + HMAC + preservasi token angka) | **Terimplementasi & teruji** (M1–M3) |
| API Auth (`X-API-Key` HMAC-SHA256 + pepper), Scope, Local Rate Limit, Admission | **Terimplementasi & teruji** |
| Scheduler, Outbox Dispatcher, Worker Pool + Heartbeat, PEL Reaper, XRANGE Reconciler | **Terimplementasi & teruji** |
| Prometheus + Alert Rules + Grafana Dashboard (`obs` profile) | **Terimplementasi** (`deployments/prometheus/`, `deployments/grafana/`) |
| `payment.capture` (mock), `report.generate` + MinIO, manual dead-job requeue | Opsional / Ditunda ([backlog](docs/post-mvp.md)) |

## Dokumentasi & Proyek

- **Panduan & Referensi:** [Dokumentasi pengguna](docs/README.md) · [Installation](docs/getting-started/installation.md) · [Quickstart](docs/getting-started/quickstart.md) · [Authentication](docs/guides/authentication.md) · [Job Types](docs/guides/job-types.md) · [API Reference](docs/reference/api.md) · [Deployment](docs/operations/deployment.md) · [Monitoring](docs/operations/monitoring.md) · [Troubleshooting](docs/operations/troubleshooting.md)
- **Tata Kelola:** [CONTRIBUTING.md](CONTRIBUTING.md) · [SECURITY.md](SECURITY.md) · [CHANGELOG.md](CHANGELOG.md) · [Paket kerja agent](docs/ai/implementation-plan.md)
