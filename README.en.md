# Antriaga

> Distributed Background Job Engine — *Every Job Matters. Every Failure Has a Recovery Path.*

[Versi Bahasa Indonesia](README.md) | [System Design v4](SYSTEM_DESIGN.md) | [Comparison & Interview Notes](docs/architecture/comparison-and-interview.md) | [Worklog](docs/ai/worklog.md)

Antriaga is a distributed background job engine built with **Go 1.26 (`go 1.26.12`), Fiber v3, MySQL 8.4 (InnoDB, pure `database/sql` without ORM), and Redis 7+ Streams**. It is engineered as a verifiable portfolio implementation of core distributed reliability patterns: **transactional outbox**, **DB leases with fencing tokens**, **at-least-once delivery with downstream idempotency**, and **race-safe crash recovery** (`XPENDING` → DB preflight → `XCLAIM` → post-lock DB recheck).

## Architecture at a Glance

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

## Key Design Trade-Offs

| Decision | Rationale | Trade-Off |
|---|---|---|
| **MySQL Outbox + Redis Streams** ([ADR-0001](design/adr/ADR-0001-redis-streams-dengan-mysql-outbox.md)) | Durable state & atomic admission in MySQL; push-style `XREADGROUP BLOCK` with zero idle DB polling | Two state stores requiring `dispatcher`, PEL `reaper`, and `XRANGE` `reconciler` |
| **Pure `database/sql` without GORM** ([ADR-0002](design/adr/ADR-0002-database-sql-murni-tanpa-gorm.md)) | Explicit UoW boundaries, lock ordering (`jobs → job_attempts`), and post-lock `UTC_TIMESTAMP(3)` sampling | Manual SQL statements |
| **At-least-once + Downstream Idempotency** | Crashes after side-effect before DB commit/ACK are unavoidable | Handlers and downstream targets must be idempotent (HMAC + `Idempotency-Key`) |

## Quickstart (3 Commands)

1. Copy `.env.example` to `.env` (with random `AUTH_KEY_PEPPER_B64` and `MOCK_WEBHOOK_SIGNING_SECRET`) and start the stack:
   ```bash
   make up
   ```
2. Seed a local demo client and API key:
   ```bash
   make seed
   ```
3. Submit an `email.send` or `webhook.deliver` job:
   ```bash
   curl -X POST http://localhost:8080/api/v1/jobs \
     -H "X-API-Key: <ANTRIAGA_API_KEY>" \
     -H "Idempotency-Key: demo-1" \
     -H "Content-Type: application/json" \
     -d '{"type":"email.send","payload_version":1,"payload":{"to":"user@example.com","template":"welcome","subject":"Hi"}}'
   ```

Or run the automated verification scripts on Windows PowerShell:
- **Smoke E2E:** `powershell -ExecutionPolicy Bypass -File scripts/smoke-m2.ps1 -Teardown`
- **Crash Recovery Demo (1 command):** `powershell -ExecutionPolicy Bypass -File scripts/demo-crash.ps1 -Teardown`
- **Benchmark + MySQL-only Baseline:** `powershell -ExecutionPolicy Bypass -File scripts/bench.ps1 -Jobs 200 -Teardown`
- **Observability Stack (Prometheus + Grafana):** `docker compose -f deployments/docker-compose.yml --profile obs up -d`

## Measured Demo & Benchmark Results

Measured on local Docker Desktop (Windows, 7.7 GB RAM, MySQL 8.4 `READ COMMITTED`, Redis 7 AOF `noeviction`):

- **Crash Recovery Demo (`scripts/demo-crash.ps1 -Teardown`):** 2 workers, 12 `webhook.deliver` jobs, 1 worker killed mid-flight with `SIGKILL` → **12/12 `completed`, 0 lost jobs**.
- **Race-Injection & Integration Suite (`tests/integration/...`):** M1–M3 suites (post-lock lease expiry, concurrent reapers, `queued` PEL recovery without incrementing `attempts`, failed `retrying` ACK, `XRANGE` reconciler, concurrent `NOGROUP`) **PASS** on real MySQL 8.4 + Redis 7 Testcontainers.
- **200-Job Benchmark (`cmd/loadgen`):**
  - **Antriaga (1 worker):** `33.35 jobs/s`, `p50_wait=1409 ms`, `p95_wait=1888 ms`, `p95_e2e=1917 ms`, `dup_completed=0`.
  - **Antriaga (5 workers, single laptop host):** `18.71 jobs/s`, `p95_wait=3438 ms`, `dup_completed=0` (single-host CPU/MySQL contention across 5 worker containers + API).
  - **MySQL-only `SKIP LOCKED` (1 vs 5 workers):** `29.44 jobs/s` (`p95_wait=5310 ms`, `200` poll queries) / `82.92 jobs/s` (`p95_wait=1181 ms`, `207` poll queries). See [Comparison & Interview Notes](docs/architecture/comparison-and-interview.md).
- **MySQL Backup & Restore (`scripts/backup-restore-test.ps1`):** `clients=1`, `api_keys=3`, `jobs=427`, `job_attempts=427`, `outbox_events=427` 100% row-count parity after restore (`dump=0.73s`, `restore/RTO=1.50s`).

## MVP Scope & Status

| Feature | Status |
|---|---|
| `email.send` (v1), `webhook.deliver` (v1 + HMAC + raw numeric token preservation) | **Implemented & verified** (M1–M3) |
| API Auth (`X-API-Key` HMAC-SHA256 + pepper), Scope, Local Rate Limit, Admission | **Implemented & verified** |
| Scheduler, Outbox Dispatcher, Worker Pool + Heartbeat, PEL Reaper, XRANGE Reconciler | **Implemented & verified** |
| Prometheus + Alert Rules + Grafana Dashboard (`obs` profile) | **Implemented** (`deployments/prometheus/`, `deployments/grafana/`) |
| `payment.capture` (mock), `report.generate` + MinIO, manual dead-job requeue | Optional / Deferred ([backlog](docs/post-mvp.md)) |

## Documentation & Project

- **Guides & Reference:** [User Docs](docs/README.md) · [Installation](docs/getting-started/installation.md) · [Quickstart](docs/getting-started/quickstart.md) · [Authentication](docs/guides/authentication.md) · [Job Types](docs/guides/job-types.md) · [API Reference](docs/reference/api.md) · [Deployment](docs/operations/deployment.md) · [Monitoring](docs/operations/monitoring.md) · [Troubleshooting](docs/operations/troubleshooting.md)
- **Governance:** [CONTRIBUTING.md](CONTRIBUTING.md) · [SECURITY.md](SECURITY.md) · [CHANGELOG.md](CHANGELOG.md) · [Implementation Plan](docs/ai/implementation-plan.md)
