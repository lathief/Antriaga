# Changelog

Catatan ini memuat riwayat implementasi Core MVP (M1–M3) serta perubahan dokumen dan kontrak blueprint. Rilis resmi bertag akan dicatat setelah tag versi pertama dipublikasikan.

## Unreleased — Milestone 3 Implementation & Portfolio Deliverables (`feat/phase-3-m3`)

### Added (implemented & verified)

- **Scheduler, Reaper & Reconciler (`cmd/maintenance`):** `internal/application/ports/maintenance.go`, `mysql.MaintenanceStore` (`ReleaseDueJobs` §9.3, `InspectForReaper` & `RecoverClaimedMessage` §§8.4/29.2 dengan `UTC_TIMESTAMP(3)` pasca-lock, `ListQueuedBatch` & `RepublishMissingQueued` §29.4), `redisstreams` maintenance (`XPENDING`, guarded `XCLAIM`, `XRANGE`, `XINFO CONSUMERS`, `XGROUP DELCONSUMER`), `internal/application/scheduler`, `internal/application/reaper` (termasuk metrik & backoff `antriaga_pel_undecodable`), serta `internal/application/reconciler`.
- **Race-Injection & Recovery Integration Tests:** `tests/integration/recovery_test.go` memverifikasi scheduler, matriks race-injection §29.3 (expired lease fencing, concurrent reapers, lock-wait expiry boundary, `queued` PEL recovery tanpa menaikkan `attempts`, failed `retrying` ACK), reconciler `XRANGE`, dan `NOGROUP` konkuren.
- **Portfolio Deliverables (`a`, `b`, `c`, `d`, `f`, `g`, `i`):**
  - `scripts/demo-crash.ps1` (demo crash 1 perintah: `SIGKILL` worker → 12/12 `completed`, 0 job hilang).
  - `cmd/loadgen` & `scripts/bench.ps1` (benchmark 200 job Antriaga 1 vs 5 worker + baseline wajib MySQL-only `SKIP LOCKED`).
  - Profil `obs` (`deployments/prometheus/{prometheus,alerts}.yml`, `deployments/grafana/provisioning/*`, `deployments/grafana/dashboards/antriaga-overview.json`).
  - `scripts/backup-restore-test.ps1` (backup/restore MySQL `antriaga` → `antriaga_restore_test`, `dump=0.73s`, `restore/RTO=1.50s`).
  - `README.md` (portofolio), `README.en.md` (English), dan `docs/architecture/comparison-and-interview.md` berbasis angka ukur nyata.

## Unreleased — Milestone 2 Implementation (M2-1 & M2-2, `feat/phase-2-m2`)

### Added (implemented & verified)

- **Redis Streams & Outbox Dispatcher (`M2-1`):** `github.com/redis/go-redis/v9@v9.7.3`, encoder/decoder 5 field wajib Redis v1 (`internal/application/ports/stream.go`), adapter `internal/adapters/outbound/redisstreams` (`XGROUP CREATE ... 0 MKSTREAM`, pemulihan `NOGROUP` runtime, `XADD`, `XREADGROUP`, `XACK`, `XLEN`), `mysql.OutboxStore` murni `database/sql` (`FOR UPDATE OF o SKIP LOCKED`, post-lock `UTC_TIMESTAMP(3)`, guard `ErrOutboxLeaseLost`), `internal/application/dispatcher`, dan proses `cmd/maintenance` dengan `/metrics` & `/health/*` pada `METRICS_ADDR`.
- **Worker Runtime, Handlers & Mock Services (`M2-2`):** `domain.RetryPolicy` (§9.4), `mysql.JobExecutionStore` (`ClaimJob`, `Heartbeat`, `FinishCompleted`/`FinishRetry`/`FinishDead` dengan lock order `jobs → job_attempts` dan post-lock `UTC_TIMESTAMP(3)`), `internal/application/worker` (bounded concurrency semaphore `COUNT <= available_slots`, heartbeat lease fencing, panic recovery, `UNSUPPORTED_PAYLOAD_VERSION_ON_WORKER`, `XACK` pasca-commit, graceful shutdown), handler `email.send` v1 & `webhook.deliver` v1 (HMAC-SHA256 v1 + pelestarian token angka JSON mentah), `cmd/worker`, `examples/mock-mailer`, `examples/mock-webhook`, wiring Docker Compose penuh (`stop_grace_period: 40s`), serta `scripts/smoke-m2.ps1`.

## Unreleased — Milestone 1 Implementation (Tasks 2–10, `feat/phase-1-m1`)

### Added (implemented & verified)

- **Fondasi Go & CI (`ANT-01`):** `go.mod` (`github.com/lathief/Antriaga`, Fiber `v3.7.0`, `go-sql-driver/mysql`, `golang-migrate`, `prometheus/client_golang`, `swag@v1.16.6`), config validation tanpa secret leak, `slog` JSON dengan redaction & truncating, middleware `X-Request-ID` & `http.request_completed`, `Makefile`, `scripts/check.ps1`, `.golangci.yml`, `.env.example`, `.github/workflows/ci.yml` (`fast`, `race`, `security` dengan `govulncheck` + `gitleaks`), dan `tests/architecture/import_boundary_test.go`.
- **Domain & Canonicalizer (`ANT-02a`):** `internal/domain` bebas infrastruktur (`Client`, `APIKey`, `Job`, `Attempt`, `OutboxEvent`, state machine, `ExecutionError`, Core MVP registry `email.send` & `webhook.deliver`, serta parser/serializer JSON kanonik §27.7 yang lulus seluruh 8 kasus `docs/examples/idempotency-cases.json`).
- **Database, Spike MySQL 8.4 & Compose (`ANT-02b`):** migrasi SQL `000001–000005` (up/down + `embed.go`), `deployments/Dockerfile` multi-stage (`builder`, `migrator`, `runtime` non-root), `deployments/docker-compose.yml`, serta tes integrasi spike MySQL 8.4 (lock-wait expiry race, `UTC_TIMESTAMP(3)` pasca-lock, batas milidetik `T-1ms`/`T`/`T+1ms`).
- **Admin CLI & Auth (`Tasks 5–6`):** `internal/platform/credentials` (32B `crypto/rand`, HMAC-SHA256 + `AUTH_KEY_PEPPER_B64`, `SplitN(..., "_", 4)`, `DummyCompare`), repository `clients`/`api_keys` murni `database/sql` (`ADR-0002`), `cmd/admin` (`clients`, `keys`, `seed` khusus lokal), `AuthenticateAPIKey` (fail-closed `503`), serta local token-bucket pre-auth per-IP & per-client rate limiter.
- **Job Intake, Query, HTTP DTOs & Swaggo (`Tasks 7–10`):** `CreateJob` dengan transaksi `READ COMMITTED`, bounded global watermark sebelum lock `clients`, dedup + `409`, per-client quota `429`, atomic job + immediate outbox, `GetJob`/`ListJobs`/`GetJobAttempts` dengan isolasi `client_id` + verifikasi indeks `EXPLAIN`, endpoint `/api/v1/jobs*`, `/health/live`, `/health/ready`, `/metrics`, Swaggo generated `docs/docs.go` + `docs/swagger.{json,yaml}`, dan Docker Compose smoke test `scripts/smoke-m1.ps1`.

## Unreleased — Documentation Blueprint v4.1

### Fixed (documentation only, audit pra-implementasi 5 Desember 2026)

- Menyelaraskan cakupan eksekusi Core MVP (`email.send` & `webhook.deliver` wajib di M1–M3; `payment.capture` opsional; `report.generate`/MinIO di M4 opsional) di `SYSTEM_DESIGN.md`, `AGENTS.md`, `docs/operations/deployment.md`, dan `docs/post-mvp.md`.
- Memperbaiki DDL §7.2: mengganti `idx_jobs_queue_status_created` menjadi `idx_jobs_client_queue_status_created (client_id, queue, status, created_at)` dan menambah `idx_jobs_status_id (status, id)` untuk cursor scan reconciler §29.4.
- Mengunci kontrak HMAC `webhook.deliver` v1 (`MOCK_WEBHOOK_SIGNING_SECRET`, `X-Antriaga-Timestamp`, `X-Antriaga-Signature: v1=<hex>`), semantik `clients.allowed_job_types` (`403 JOB_TYPE_NOT_ALLOWED`), dan perilaku `payload_version` mismatch saat rolling deploy (`UNSUPPORTED_PAYLOAD_VERSION_ON_WORKER`, bounded retry + WARN).
- Menambahkan pre-auth per-IP rate limiter (`API_PREAUTH_RATE_LIMIT_PER_IP_RPS=50`) di depan auth middleware dan memindahkan cek watermark global ke sebelum row lock `clients` di `CreateJob`.
- Mengunci kontrak HTTP sebelum Task 9: header `Location`, `Idempotency-Replayed: true` pada `202`, `/attempts` array datar `{"data":[...]}`, field opsional `details` pada error `422`/`400`, katalog `error.code` baku (menyamakan casing diagram §27.4 dan mengunci auth DB outage ke `503 SERVICE_UNAVAILABLE`), `Retry-After` delta-seconds, serta skema `/health/live` dan `/health/ready`.
- Menyelaraskan `.env.example`, `configuration.md`, dan Compose blueprint (`METRICS_ADDR`, `WORKER_SHUTDOWN_GRACE`, `stop_grace_period: 40s`, pool DB per service, Redis `--maxmemory-policy noeviction`, MySQL `--default-time-zone=+00:00` & `--transaction-isolation=READ-COMMITTED`), menambah `XGROUP DELCONSUMER` di `reaper`, `gitleaks` di CI, memisahkan metrik wajib M2/M3 vs opsional M4, menghapus sisa referensi `priority` di §24.3, dan mencatat batasan PII-at-rest/retensi MVP di `docs/operations/security.md`.
- Menambahkan [ADR-0002](design/adr/ADR-0002-database-sql-murni-tanpa-gorm.md): menyederhanakan adapter MySQL menjadi `database/sql` murni + `go-sql-driver/mysql` tanpa GORM.

### Added (documentation only)

- Dokumentasi Markdown untuk installation, quickstart, authentication, job types, submit, tracking, API reference, errors, configuration, Go example, operations, security, FAQ.
- Aturan sinkronisasi public documentation dan Swaggo untuk coding agents.
- Kebijakan pelaporan keamanan awal, termasuk kebutuhan verifikasi kanal pelaporan sebelum publikasi.

### Changed (documentation only)

- Menata ulang indeks dokumentasi pengguna, menambahkan navigasi kembali ke indeks, dan memperbarui rujukan ke `SYSTEM_DESIGN.md`.
- Memperjelas bahwa heartbeat dan finalisasi worker memakai lease aktif berdasarkan waktu MySQL setelah row lock. Menambahkan skenario expiry dan lock wait.
- Menetapkan token unik per claim outbox serta guard untuk finalisasi publish sukses maupun gagal.
- Menetapkan recovery sebelum claim MySQL untuk membuat generation/outbox baru tanpa menaikkan attempt. Memperjelas ACK ulang setelah jadwal `retrying` tersimpan.

- Menyamakan format pesan Redis v1 dan contoh `XADD`, serta menentukan penanganan envelope invalid atau versi yang belum didukung.
- Menetapkan rekonsiliasi berbasis bukti kehilangan Stream ID, termasuk tes yang membedakan pesan hilang dari backlog normal.
- Memisahkan verifikasi rollback ANT-03 dari assertion respons HTTP pada tugas berikutnya.

- Menetapkan pemulihan consumer group saat `NOGROUP` dan runbook untuk envelope Redis rusak dengan generation pengganti sebelum ACK.
- Membakukan canonical request dan key case-sensitive untuk ANT-03, termasuk fixture ekuivalensi dan konflik.

- Menetapkan bootstrap Compose dengan MySQL sehat dan migrasi sukses sebelum proses aplikasi dimulai. API dapat mulai saat Redis belum siap.
- Menyeragamkan waktu awal `available_at` pada setiap insert outbox dan menambahkan skenario verifikasi.

- Menetapkan limiter API yang independen dari Redis, kuota job aktif sejak status scheduled, dan ambang operasional untuk penerimaan job baru.
- Menetapkan object key report privat per client, job, dan attempt, dengan publikasi referensi hasil hanya melalui finalisasi lease yang sah.

- Mempertahankan token angka webhook dengan kolom payload teks JSON tervalidasi, mengisolasi idempotensi payment mock per client, dan melindungi pesan belum delivered saat trimming Redis.

### Fixed (documentation only, review 26 November 2026)

- Memilih satu aturan jadwal: insert baru dengan `scheduled_at` yang tidak lebih besar dari waktu MySQL ditolak (`422`). Retry identik tetap menemukan job asal.
- Menyeragamkan nama variabel pepper menjadi `AUTH_KEY_PEPPER_B64` dan menambah kolom `api_keys.pepper_version`.
- Menyelaraskan ERD dengan DDL (`payload` teks, `idempotency_key` biner, kolom `priority`, `started_at`, `request_hash`).
- Menetapkan seq outbox pertama job terjadwal (2) dan aturan parsing key `SplitN(…, "_", 4)`.
- Mengganti path modul placeholder dengan `github.com/lathief/Antriaga`, mem-pin `swag` v1.16.6, dan mencatat Go 1.26 untuk Fiber v3.7.0.
- Menambah catatan Windows (tanpa `make`, `-race` butuh CGO) dan catatan limiter per replica.

### Changed (documentation only, tinjau ulang pemindahan)

- Bagian 31–34 blueprint dipulihkan ke isi penuh (SQL `job_events`, contoh payload requeue, dan query insiden). Hanya istilah disesuaikan dengan proses `maintenance`.
- [development-workflow.md](docs/ai/development-workflow.md) ditinjau ulang: §36.1 dan §36.2 (job type bertahap, skill eksternal), §37.1 (berkas pendukung), §42.3 dan §42.4 (CI bertingkat, `-trimpath`, gerbang spike MySQL dan demo crash), §43 (urutan setelah M1 selaras dengan rencana), dan §44.
- Template task (§37.3) dan format handoff (§44) menaut ke sumber tunggal di `task-template.md` dan `worklog.md`.

### Changed (documentation only, penyederhanaan cakupan)

- Scheduler, dispatcher, dan reaper berjalan dalam satu proses `maintenance` (service Compose: `api`, `worker`, `maintenance`). Nilai `component` di log tidak berubah.
- Kolom `priority` dan `last_used_at` dihapus dari skema MVP. `XAUTOCLAIM` dihapus dari alur utama. Pesan PEL yang tidak terbaca diperiksa ulang dengan backoff dan metrik `antriaga_pel_undecodable`.
- Bagian 36–44 blueprint dipindah ke [development-workflow.md](docs/ai/development-workflow.md) dengan nomor bagian dipertahankan. Bagian 39–41 (daftar skill dan prompt pack) dihapus. Kerangka `docs/runbooks/` dihapus. (Bagian 31–34 sempat diringkas lalu dipulihkan, lihat entri di bawah.)
- Rencana: spike pembuktian MySQL sebagai tes pertama Task 4, kontrak handler di Task 3, CI bertingkat, profil Compose `core` dan `obs`, deliverable backup dan restore, varian MySQL saja wajib diukur, dan definisi selesai portofolio M1 sampai M3.
- Tidak ada klaim demo, status CI, atau angka ukur.

### Added (documentation only, review multi-peran)

- [Halaman produk](docs/product.md) (pengguna, masalah, tiga metrik sukses yang belum diukur) dan [ADR-0001](design/adr/ADR-0001-redis-streams-dengan-mysql-outbox.md) dengan tabel pembanding alternatif.
- Catatan rencana di [deployment](docs/operations/deployment.md): grace period shutdown, kapasitas koneksi MySQL, dan MySQL sebagai titik tunggal kegagalan.
- Variabel `METRICS_ADDR` dan `PER_QUEUE_CONCURRENCY_<QUEUE>` di [konfigurasi](docs/reference/configuration.md), serta catatan endpoint metrics per proses di [monitoring](docs/operations/monitoring.md). Semuanya direncanakan.
- Paragraf positioning di README, dan dua kandidat backlog baru: callback saat job selesai dan webhook terdaftar per client.

### Changed (documentation only, review multi-peran)

- Rencana implementasi: `govulncheck` dan rencana `METRICS_ADDR` di Task 2, `stop_grace_period` dan seed lokal di Task 4, admisi global berbatas dan SQL eksplisit di Task 7, keputusan `Location`, penanda replay, field respons, dan error per field di Task 9, target tiga perintah di Task 10, deliverable g dan h, serta risiko titik tunggal MySQL.
- Tidak ada klaim demo, status CI, atau angka ukur. Semuanya berstatus direncanakan.

### Changed (documentation only, review portofolio)

- Menambah bagian [Prioritas portofolio](docs/ai/implementation-plan.md#prioritas-portofolio): cakupan inti `email.send` dan `webhook.deliver`, `payment.capture` opsional, `report.generate` dan MinIO ditunda ([backlog](docs/post-mvp.md)).
- Menambah deliverable portofolio yang direncanakan (demo crash, ukur, README portofolio, versi Inggris, pemindahan bagian proses AI, dokumen pembanding), metrik dasar bersama M2/M3, opsi requeue sederhana, dan risiko baru. Task 2 mewajibkan CI yang benar-benar berjalan.
- Tidak ada klaim demo, status CI, atau angka ukur. Semuanya berstatus direncanakan.

### Changed (documentation only, tindak lanjut review kedua)

- Memperbarui status Task 1 dan menandai klaim pemeriksaan tautan lama (130 dan 138) sebagai belum terverifikasi.
- Menambah prasyarat lingkungan pada Task 2 dan keputusan bentuk respons sebelum handler pada Task 9.
- Mencatat keputusan review di `docs/ai/decisions.md` dan memasukkan rotasi pepper ke backlog P1.

### Added (documentation only, review 26 November 2026)

- `CONTRIBUTING.md`, [template task](docs/ai/task-template.md), kerangka runbook (dihapus kemudian karena folder kosong), dan [template ADR](design/adr/ADR-0000-template.md).

### Added (agent planning)

- [Rencana implementasi M1](docs/ai/implementation-plan.md), [matriks verifikasi](docs/ai/verification.md), [catatan keputusan](docs/ai/decisions.md), dan [format handoff](docs/ai/worklog.md).
- [Backlog setelah MVP](docs/post-mvp.md) dengan prasyarat, pemicu, dan kriteria selesai per kandidat.

Lihat [desain sistem](SYSTEM_DESIGN.md) dan [worklog](docs/ai/worklog.md) untuk kontrak lengkap dan bukti verifikasi M1–M3.
