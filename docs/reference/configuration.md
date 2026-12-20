# Referensi konfigurasi

> Variabel berikut diselaraskan langsung dengan loader konfigurasi aktual di [`internal/platform/config/config.go`](../../internal/platform/config/config.go) (`LoadAPI`, `LoadAdmin`, `LoadMaintenance`, `LoadWorker`) dan `.env.example`. **Default ini adalah starting values untuk pengembangan lokal/awal**, bukan konfigurasi produksi siap-pakai.

| Area | Variable | Default kode & catatan per proses |
|---|---|---|
| Runtime | `APP_ENV`, `APP_NAME`, `APP_VERSION` | `local` / `antriaga` / `dev` (dibaca semua proses: `api`, `admin`, `maintenance`, `worker`) |
| HTTP | `HTTP_ADDR` | `:8080` (`api` saja) |
| Swagger | `ENABLE_SWAGGER` | Default `true` saat `APP_ENV=local`, `false` di selain `local` (`api` saja) |
| Logging | `LOG_LEVEL`, `LOG_FORMAT` | Default kode `info` (`debug`/`info`/`warn`/`error`) dan `json` (hanya `json` diterima). Output `api`/`worker`/`maintenance` ke `stdout`; `admin` ke `stderr` (`LOG_OUTPUT` tidak digunakan) |
| Logging | `LOG_INCLUDE_SOURCE`, `LOG_ACCESS_HEALTHCHECK`, `LOG_MAX_MESSAGE_BYTES` | `false`, `false`, `4096` (`LOG_ACCESS_HEALTHCHECK` khusus `api`; `admin` tidak membaca `LOG_FORMAT`/`LOG_INCLUDE_SOURCE`) |
| Database | `MYSQL_DSN` | Go MySQL DSN untuk semua proses aplikasi (`parseTime=true&loc=UTC`); **wajib** untuk `admin`, `maintenance`, `worker`, dan runtime `api` |
| Migrasi | `MYSQL_MIGRATION_URL` | URL `golang-migrate` menuju DB MySQL yang sama; dipakai oleh service `migrate` dan `Makefile` |
| DB pool | `MYSQL_MAX_OPEN_CONNS`, `MYSQL_MAX_IDLE_CONNS`, `MYSQL_CONN_MAX_LIFETIME` | Default kode per proses: `api` `25/10/30m`, `worker` `15/5/30m`, `maintenance` `10/5/30m`, `admin` `5/2/5m` (hardcoded) |
| Redis | `REDIS_ADDR`, `REDIS_PASSWORD`, `REDIS_DB` | `api`: hanya `REDIS_ADDR` (default `""`, opsional untuk TCP probe `/health/ready`). `worker` & `maintenance`: `REDIS_ADDR` wajib (default `redis:6379`), `REDIS_PASSWORD=""`, `REDIS_DB=0` |
| Redis | `REDIS_CONSUMER_GROUP` | `antriaga-workers` (`worker` & `maintenance`) |
| Redis | `REDIS_STREAM_PREFIX` | `antriaga:queue:` (`worker` & `maintenance`) |
| Worker | `WORKER_CONCURRENCY` | `10` slot global per instance (`worker`) |
| Worker | `REDIS_CONSUME_BATCH_MAX` | `10`, otomatis dibatasi tidak melebihi slot tersedia (`worker`) |
| Worker | `WORKER_SHUTDOWN_GRACE` | `30s`; pastikan `stop_grace_period` platform lebih besar (`deployments/docker-compose.yml` menyetel `40s`) |
| Worker | `PER_QUEUE_CONCURRENCY_<QUEUE>` | **Belum diimplementasikan di Core MVP** (kandidat pasca-pengukuran M3 pada [blueprint §28.1](../../SYSTEM_DESIGN.md)) |
| Observability | `METRICS_ADDR` | Default `:9100` (`worker` dan `maintenance`); melayani `/metrics`, `/health/live`, dan `/health/ready`. Di Compose dipetakan ke host `9101` (`maintenance`) dan `9102-9110` (`worker`) |
| Retry | `JOB_DEFAULT_MAX_ATTEMPTS` | `5` (`api`, rentang validasi request `1..10`) |
| Retry | `RETRY_BASE_DELAY`, `RETRY_MAX_DELAY` | `5s`, `15m` (`worker`) |
| Retry | `RETRY_JITTER_PERCENT` | `20` (`worker`, rentang `0..100`) |
| Lease | `JOB_LEASE_TTL`, `JOB_HEARTBEAT_INTERVAL` | `90s`, `30s` (`worker`; heartbeat wajib `< lease_ttl`) |
| Timeout | `JOB_EXECUTION_TIMEOUT` | `5m` (`worker`) |
| Scheduling | `SCHEDULER_INTERVAL`, `DISPATCHER_INTERVAL`, `REAPER_INTERVAL` | `1s`, `500ms`, `15s` (`maintenance`) |
| Outbox | `OUTBOX_LEASE_TTL`, `OUTBOX_PUBLISH_TIMEOUT` | `30s`, `5s` (`maintenance`; publish timeout wajib positif dan `< OUTBOX_LEASE_TTL`) |
| Recovery | `REAPER_MIN_IDLE`, `REAPER_CONSUMER_IDLE`, `RECONCILER_INTERVAL` | `120s`, `30m`, `30s` (`maintenance`) |
| Admission | `API_PREAUTH_RATE_LIMIT_PER_IP_RPS` | `50` RPS per IP sebelum auth middleware (`api`, cegah flood query ke `api_keys`) |
| Admission | `API_RATE_LIMIT_PER_CLIENT_RPS`, `API_RATE_LIMIT_MAX_CLIENTS` | `20` RPS per API replica dan maks `10000` bucket lokal (batas ini dipakai baik oleh limiter per-client maupun pre-auth limiter per-IP di `api`) |
| Admission | `API_MAX_OUTSTANDING_PER_CLIENT` | `1000` job aktif per client di MySQL (`api`, termasuk `queued`, `scheduled`, `retrying`, `processing`) |
| Admission | `API_OUTSTANDING_HIGH_WATERMARK`, `API_OUTBOX_HIGH_WATERMARK` | `20000` job aktif global atau `10000` outbox pending/publishing sebelum `503 SYSTEM_BACKPRESSURE` (`api`) |
| Payload | `JOB_MAX_PAYLOAD_BYTES` | `262144` (256 KiB, `api`) |
| Storage (M4) | `MINIO_ENDPOINT`, `MINIO_ACCESS_KEY`, `MINIO_SECRET_KEY`, `MINIO_BUCKET` | **Opsional M4 / belum diimplementasikan** (`report.generate`, tidak dibaca oleh kode Core MVP) |
| Mock | `MOCK_MAILER_URL`, `MOCK_WEBHOOK_URL` | Default `http://mock-mailer:8080`, `http://mock-webhook:8080` (`worker`). `MOCK_PAYMENT_URL` belum diimplementasikan di Core MVP |
| Mock | `MOCK_WEBHOOK_SIGNING_SECRET` | **Wajib dan rahasia** untuk `worker` dan `mock-webhook` (HMAC-SHA256 `X-Antriaga-Signature`, fail-fast jika kosong) |
| Auth | `AUTH_KEY_PEPPER_B64` | **Wajib dan rahasia** untuk `api` dan `admin` (base64 raw random ≥ 32 bytes; tidak dibutuhkan `worker`/`maintenance`) |
| Auth | `API_KEY_ENVIRONMENT` | `test` atau `live` (`api` & `admin`, default `test`) |
| Auth | `API_KEY_DEFAULT_EXPIRY_DAYS` | `90` (`admin` saja) |
| Auth | `AUTH_MAX_API_KEY_LENGTH` | `256` (`api` saja, batas panjang header `X-API-Key`) |

## Catatan koneksi MySQL

`MYSQL_MAX_OPEN_CONNS` berlaku **per proses**. Total koneksi semua proses harus di bawah `max_connections` MySQL. Hitungan dan contohnya ada di [deployment](../operations/deployment.md#kapasitas-koneksi-mysql).

## Catatan limiter

`API_RATE_LIMIT_PER_CLIENT_RPS` berlaku **per replica API**. Dengan N replica, laju efektif per client dapat mencapai N kali nilai itu. Kuota job aktif (`API_MAX_OUTSTANDING_PER_CLIENT`) dihitung di MySQL dan tidak bergantung pada jumlah replica.

## Konfigurasi aman

- Jangan menaruh `AUTH_KEY_PEPPER_B64`, password DB/Redis, atau MinIO secret di Git.
- Pepper salah/hilang membuat key lama tidak dapat diverifikasi; rencanakan proses reissue/rotation sebelum rotasi pepper.
- Gunakan HTTPS, restricted MySQL/Redis network, dan internal-only metrics/Swagger.
- Redis AOF/persistence dan backup MySQL perlu strategi operasional; **Redis tidak menggantikan MySQL**.
- Jangan memakai parameter dokumentasi sebagai jaminan throughput. Lakukan load test nyata sebelum mengubah slot worker dan pool DB.

## Hubungan antar timeout

`JOB_HEARTBEAT_INTERVAL` harus lebih kecil dari `JOB_LEASE_TTL`. Setelah MySQL menyatakan lease kedaluwarsa, worker kehilangan hak memperpanjang lease dan menyimpan hasil. `REAPER_MIN_IDLE` menyaring pesan Redis yang perlu diperiksa, lalu reaper menggunakan waktu dan state MySQL untuk memutuskan pemulihan. Lihat [desain worker dan recovery](../../SYSTEM_DESIGN.md#92-claim-dan-eksekusi-job).

## Konfigurasi staging/production

Minimal siapkan env berbeda, secret manager, reverse proxy TLS, DB backups dan migration playbook. Gunakan `LOG_FORMAT=json`; `LOG_LEVEL=info` biasanya lebih aman untuk volume produksi; larang body payload/credential dalam logs. Review [Deployment](../operations/deployment.md) dan [Security](../operations/security.md).

[Kembali ke indeks dokumentasi](../README.md)
