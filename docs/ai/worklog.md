# Handoff implementasi Antriaga

Catat satu entri per pekerjaan. Gunakan ID kartu atau issue, dan sertakan commit jika tersedia. Tandai hasil sebagai `LULUS`, `GAGAL`, atau `BELUM DIJALANKAN` sesuai bukti. Sertakan alasan dan prasyarat untuk pemeriksaan yang tertunda.

## Entri awal — Paket kerja agent

- **Status:** dokumen perencanaan disiapkan. Implementasi runtime belum dimulai di snapshot ini.
- **Perubahan:** kartu tugas awal, skenario verifikasi, catatan keputusan, changelog blueprint, dan backlog setelah MVP.
- **Verifikasi dokumentasi:** pemeriksaan PowerShell lulus untuk 130 tautan relatif, struktur Markdown, dan tiga kartu tugas awal. *(Klaim historis, belum terverifikasi: skripnya tidak ada di repositori. Verifikasi ulang pada Task 1 memakai skrip sementara: 161 tautan, 0 rusak.)*
- **Verifikasi runtime:** belum dijalankan. Server dan suite pengujian belum tersedia.
- **Tugas terdekat:** [Task 2 (ANT-01) — Fondasi Go dan proses API](implementation-plan.md), setelah Task 1 (perbaikan dokumen).

## Review lanjutan — Kontrak worker dan tes penerimaan

- **Status:** pembaruan blueprint selesai.
- **Verifikasi dokumentasi:** Format XADD dibandingkan dengan payload v1. Kontrak rekonsiliasi, fencing state saat recheck, retensi Stream ID, dan kriteria ANT-03 diperiksa secara statis. Pemeriksaan tautan dan keberadaan fixture cURL lulus.
- **Verifikasi runtime:** belum dijalankan karena suite dan runtime belum tersedia.
- **Tugas berikutnya:** kartu fondasi yang tercantum pada entri awal.

## Review tiga proyek — isolasi report dan penerimaan job

- **Kontrak** — worker menulis report dengan key per client, job, dan attempt. Attempt dengan finalisasi sah menerbitkan referensi hasil. API memakai limiter lokal dan admisi MySQL, termasuk untuk job scheduled dan retrying, selama Redis putus. Blueprint, referensi API/konfigurasi, contoh payload, serta matriks tes sudah diselaraskan.
- **Bukti** *(klaim historis, belum terverifikasi; skrip tidak ada di repositori)* — pemeriksaan Python dan `bash -n` lulus untuk 138 tautan, contoh Bash/JSON, fixture dedup, nilai konfigurasi admission, dan payload report tanpa key pilihan client.
- **Tahap berikutnya** — ANT-01 untuk fondasi, lalu ANT-03 untuk satu alur email dengan transactional outbox serta admisi baru. Tes Redis outage dan isolasi report menunggu runtime terkait.

## Review lanjutan — precision, payment mock, dan trimming

- **Kontrak** — payload JSON tervalidasi disimpan sebagai teks UTF-8. Key mock payment scoped ke client dan payment ID, dengan konflik permanen jika tuple berbeda. Trimming Redis 7 menjaga batas posisi delivery, PEL, dan bukti settlement MySQL.
- **Bukti** *(klaim historis, belum terverifikasi)* — pemeriksaan Python dan `bash -n` mencakup 138 tautan lokal, contoh Bash/JSON, dan kecocokan kontrak kolom, error mock, serta aturan cutoff trimming.
- **Berikutnya** — ANT-01, lalu skema dan submit. Uji round-trip angka webhook dan payment mock ketika handler tersedia. Uji cleanup Redis pada milestone P1.

## Task 1 — Perbaikan dokumen hasil review (branch `docs/review-fixes`)

- **Tujuan dan status:** menutup temuan review 26 November 2026. Selesai. Commit `1e57d5b`, di-merge ke `master` lewat PR #1 (`d166d0e`).
- **Berkas:** `SYSTEM_DESIGN.md`, `AGENTS.md`, `CHANGELOG.md`, `README.md`, `docs/README.md`, `docs/reference/configuration.md`, `docs/getting-started/installation.md`, `docs/ai/implementation-plan.md`. Baru: `CONTRIBUTING.md`, `docs/ai/task-template.md`, `docs/runbooks/README.md`, `design/adr/ADR-0000-template.md`.
- **Perubahan kontrak:** aturan `scheduled_at` masa lalu (ditolak 422), nama `AUTH_KEY_PEPPER_B64`, kolom `api_keys.pepper_version`, seq outbox pertama job terjadwal (2), parsing key `SplitN(…, "_", 4)`, ERD diselaraskan dengan DDL.
- **Pemeriksaan:** skrip Python sementara memeriksa 161 tautan relatif Markdown: 0 rusak (LULUS). Klaim 130 dan 138 tautan pada entri lama tidak diverifikasi ulang dan tidak ada skripnya di repositori.
- **Belum dijalankan:** lint Markdown dan seluruh tes runtime (belum ada kode).
- **Berikutnya:** Task 2 (fondasi Go dan `scripts/check.ps1`).

## Tindak lanjut review kedua (branch `docs/review-followup`)

- **Tujuan dan status:** menutup sisa catatan review sebelum Task 2. Hanya dokumen, tidak ada kode.
- **Perubahan:** status Task 1 diperbarui, klaim pemeriksaan tautan lama ditandai belum terverifikasi, prasyarat lingkungan ditambah ke Task 2, keputusan bentuk respons ditambah ke Task 9, keputusan review dicatat di `decisions.md`, dan rotasi pepper masuk backlog P1.
- **Pemeriksaan:** pemeriksa tautan sementara (di luar repositori) dijalankan setelah perubahan. Hasilnya ada di entri commit PR.
- **Belum dijalankan:** `go version`, `docker version`, `gcc --version`. Pengecekan itu menjadi langkah pertama Task 2.
- **Berikutnya:** Task 2 setelah branch ini di-merge.

## Review portofolio (branch `docs/portfolio-reprioritize`)

- **Tujuan dan status:** menyesuaikan rencana untuk tujuan portofolio backend middle/senior. Rencana diperbarui, belum ada kode.
- **Berkas:** `docs/ai/implementation-plan.md`, `docs/ai/decisions.md`, `docs/post-mvp.md`, `docs/ai/worklog.md`, `CHANGELOG.md`, `README.md`.
- **Perubahan:** bagian Prioritas portofolio (inti `email.send` dan `webhook.deliver`), catatan cakupan di Task 3, 7, dan 9, CI nyata di Task 2, deliverable portofolio (demo crash, ukur, README, versi Inggris, pemindahan §36–§44, pembanding alternatif), metrik dasar bersama M2/M3, opsi requeue, dan risiko baru. Nomor Task 1 sampai 10 tidak berubah.
- **Koreksi:** pada Task 2 ada duplikasi teks `go mod init` hasil edit sebelumnya, sudah dirapikan.
- **Pemeriksaan:** pemeriksa tautan sementara (di luar repositori) dijalankan, hasil di bawah entri CHANGELOG dan laporan commit.
- **Belum dijalankan:** lint Markdown. Tidak ada tes runtime karena belum ada kode. Tidak ada demo, benchmark, atau status CI yang diklaim.
- **Berikutnya:** Task 2 setelah branch ini di-merge. Pemindahan §36–§44 dijadwalkan setelah M1.

## Review multi-peran (branch `docs/multirole-review`)

- **Tujuan dan status:** mencatat hasil review dari lima peran ke dokumen. Hanya dokumen, tidak ada kode.
- **Temuan per peran:**
  - **Backend:** hitungan admisi global berbatas, SQL eksplisit di jalur panas.
  - **DevOps/SRE:** grace period platform di atas 30 detik, kapasitas koneksi MySQL, `METRICS_ADDR` per binary, dashboard dan alert sebagai berkas, `govulncheck`, image GHCR, MySQL sebagai titik tunggal.
  - **Principal:** positioning proyek di README dan ADR-0001 dengan pembanding alternatif.
  - **Product owner:** halaman produk dengan pengguna dan tiga metrik sukses, catatan `priority` tidak diekspos.
  - **Pengguna:** seed lokal untuk quickstart, `Location` dan penanda replay, field respons, error validasi per field. Callback saat selesai dan webhook terdaftar per client masuk backlog.
- **Berkas:** `docs/ai/implementation-plan.md`, `docs/ai/decisions.md`, `docs/operations/deployment.md`, `docs/operations/monitoring.md`, `docs/reference/configuration.md`, `docs/reference/api.md`, `docs/getting-started/quickstart.md`, `docs/post-mvp.md`, `docs/README.md`, `README.md`, `CHANGELOG.md`. Baru: `docs/product.md`, `design/adr/ADR-0001-redis-streams-dengan-mysql-outbox.md`.
- **Pemeriksaan:** pemeriksa tautan relatif dijalankan setelah perubahan, hasilnya dicatat di laporan commit.
- **Belum dijalankan:** lint Markdown. Tidak ada tes runtime karena belum ada kode. Tidak ada klaim ukur, demo, atau status CI. Semua catatan baru berstatus rencana dan belum diverifikasi.
- **Branch:** `docs/portfolio-reprioritize` sudah di-merge lewat PR #3, jadi pekerjaan ini memakai branch baru dari `master`.
- **Berikutnya:** Task 2 setelah branch ini di-merge.

## Penyederhanaan cakupan (branch `docs/simplify-scope`)

- **Tujuan dan status:** menerapkan hasil review senior backend, principal, dan DevOps: kurangi yang tidak perlu, tutup celah kecil. Hanya dokumen, tidak ada kode.
- **Perubahan utama:**
  - Satu proses `maintenance` menggantikan tiga proses scheduler, dispatcher, dan reaper.
  - Skema MVP tanpa `priority` dan `last_used_at`. `XAUTOCLAIM` keluar dari alur utama. Ada penanganan pesan PEL tidak terbaca.
  - Bagian 36–44 dipindah ke `docs/ai/development-workflow.md` (§39–§41 dihapus). Bagian 31–34 sempat diringkas lalu dipulihkan (lihat entri berikutnya). Kerangka `docs/runbooks/` dihapus.
  - Rencana: spike MySQL sebagai tes pertama Task 4, kontrak handler, CI bertingkat, profil Compose `core` dan `obs`, deliverable backup dan restore, varian MySQL saja wajib diukur, definisi selesai M1 sampai M3.
- **Ukuran blueprint:** sebelumnya 3.696 baris, kini 3.247 baris (`wc -l`) setelah bagian 31–34 dipulihkan. `docs/ai/development-workflow.md` berisi 222 baris.
- **Pemeriksaan:** pemeriksa tautan relatif dijalankan setelah perubahan. Anchor yang diacu dicocokkan manual dengan judul bagian. Hasil ada di laporan commit.
- **Belum dijalankan:** lint Markdown. Tidak ada tes runtime karena belum ada kode. Semua catatan baru berstatus rencana dan belum diverifikasi.
- **Berikutnya:** Task 2 setelah branch ini di-merge.

## Tinjau ulang pemindahan dan pemulihan detail (branch `docs/simplify-scope`)

- **Tujuan dan status:** menutup dua catatan dari entri sebelumnya: isi §36–§44 yang dipindah belum ditinjau, dan ringkasan §31–§34 menghapus detail desain. Hanya dokumen.
- **Pemulihan:** bagian 31–34 dikembalikan ke isi penuh dari commit `1ca90e4` (SQL `job_events`, contoh payload requeue, query insiden, langkah cleanup). Penyesuaian hanya istilah `maintenance` di tabel runbook dan satu kalimat bahwa folder `docs/runbooks/` dibuat saat runbook pertama ditulis.
- **Tinjau ulang `docs/ai/development-workflow.md`:**
  - §36: judul pembuka, urutan sumber kebenaran, dan batas job type disesuaikan dengan pengerjaan bertahap serta penghapusan §39–§41.
  - §37: tabel berkas pendukung ditambah rencana implementasi, matriks verifikasi, dan `CONTRIBUTING.md`. Template task menaut ke `task-template.md`.
  - §42: build memakai `-trimpath`, CI bertingkat, dan gerbang M1, M3, M4 disesuaikan dengan spike MySQL, demo crash, dan status opsional M4.
  - §43: urutan lama (sebagian bentrok dengan Task 1–10, termasuk "CI skeleton") diganti urutan setelah M1 yang selaras dengan rencana.
  - §44: format handoff menaut ke `worklog.md`.
- **Pemeriksaan:** pemeriksa tautan relatif 253 tautan, 0 rusak. Anchor antar-dokumen 31, 0 hilang. Tabel Markdown terputus: 0. Semuanya LULUS. Sisa rujukan §39–§41 hanya catatan penghapusan.
- **Belum dijalankan:** lint Markdown. Tidak ada tes runtime karena belum ada kode. Isi §36.2, §38, dan §42.2 tidak diubah karena sudah sesuai, tetapi belum diuji terhadap kode nyata.
- **Berikutnya:** Task 2 setelah branch ini di-merge.

## Audit desain pra-implementasi (branch `docs/audit-fixes`)

- **Tanggal dan status:** 5 Desember 2026. Menutup temuan audit desain 5 peran (Principal, Backend, DevOps, CISO, PO) sebelum coding dimulai. Hanya dokumen, tidak ada kode.
- **Berkas:** `SYSTEM_DESIGN.md`, `AGENTS.md`, `CHANGELOG.md`, `docs/post-mvp.md`, `docs/reference/api.md`, `docs/reference/configuration.md`, `docs/reference/errors.md`, `docs/operations/deployment.md`, `docs/operations/security.md`, `docs/ai/implementation-plan.md`, `docs/ai/decisions.md`, `docs/ai/worklog.md`.
- **Perubahan utama:**
  - Menyelaraskan cakupan eksekusi Core MVP (`email.send` & `webhook.deliver` di M1–M3; `payment.capture` opsional; `report.generate`/MinIO di M4 opsional).
  - Menambah/memperbaiki indeks `jobs` (`idx_jobs_client_queue_status_created` & `idx_jobs_status_id`), `XGROUP DELCONSUMER` di `reaper`, kontrak HMAC `webhook.deliver` v1 (`MOCK_WEBHOOK_SIGNING_SECRET`, `X-Antriaga-Timestamp`, `X-Antriaga-Signature`), dan semantik `allowed_job_types`.
  - Menambah pre-auth per-IP rate limiter (`API_PREAUTH_RATE_LIMIT_PER_IP_RPS=50`), memindahkan cek watermark global sebelum lock baris `clients`, mengunci kontrak HTTP (`Location`, `Idempotency-Replayed: true`, `/attempts` array datar, `422 details`, katalog `error.code` baku, `Retry-After` delta-seconds, `/health/*`), dan mengunci perilaku `payload_version` mismatch di worker (`UNSUPPORTED_PAYLOAD_VERSION_ON_WORKER`).
  - Menyelaraskan `.env.example`, `configuration.md`, dan Compose (`METRICS_ADDR`, `stop_grace_period: 40s`, pool DB per service, Redis `noeviction`, MySQL `UTC` & `READ-COMMITTED`), menambah `gitleaks` di CI, memisahkan metrik M2/M3 vs M4, dan mencatat batasan PII-at-rest/retensi MVP di `security.md`.
  - Menambahkan [ADR-0002](../../design/adr/ADR-0002-database-sql-murni-tanpa-gorm.md): menyederhanakan adapter MySQL menjadi `database/sql` murni + `go-sql-driver/mysql` tanpa GORM.
- **Pemeriksaan:** skrip PowerShell memeriksa 272 tautan relatif Markdown lintas repositori: 0 rusak (`LULUS`).
- **Belum dijalankan:** lint Markdown dan seluruh tes runtime (belum ada kode Go/migrasi/Compose nyata).
- **Keputusan:** dicatat di [decisions.md](decisions.md).
- **Berikutnya:** Task 2 (`ANT-01`) setelah branch `docs/audit-fixes` di-merge, diawali pengecekan lingkungan (`go version` ≥ 1.26, `docker version`, `gcc --version`).

## Task 2 (`ANT-01`) — Fondasi Go dan proses API minimal (branch `feat/task-2-go-foundation`)

- **Tanggal dan status:** 5 Desember 2026. Selesai.
- **Prasyarat lingkungan lokal:** `go1.23.1` (otomatis beralih ke `go1.26.11` lewat `GOTOOLCHAIN=auto` untuk Fiber `v3.1.0`), Docker `29.10.1`, GCC `16.1.0` (MSYS2), Swag `v1.16.4` (akan dipin ke `v1.16.6` di Task 9).
- **Berkas baru:** `go.mod`, `go.sum`, `.gitignore`, `.env.example`, `.golangci.yml`, `Makefile`, `scripts/check.ps1`, `.github/workflows/ci.yml`, `cmd/api/main.go`, `internal/bootstrap/api.go`, `internal/platform/config/{config,config_test}.go`, `internal/platform/logger/{events,redact,logger,logger_test}.go`, `internal/adapters/inbound/http/{router,router_test}.go`, `internal/adapters/inbound/http/middleware/{request_id,access_log}.go`, `tests/architecture/import_boundary_test.go`.
- **Perintah & hasil:**
  - `gofmt -l .`: 0 file tidak terformat (`LULUS`).
  - `go vet ./...`: `LULUS`.
  - `go test ./... -count=1`: 4 paket (`http`, `config`, `logger`, `architecture`) `LULUS` (catatan Windows: sesekali muncul `unlinkat *.test.exe` saat Defender memindai file temp).
  - `go test -race ./... -count=1`: 4 paket `LULUS` (exit code `0`).
  - `go build -trimpath -o bin/api.exe ./cmd/api`: `LULUS` (exit code `0`).
  - Smoke test `bin/api.exe` (`GET /health/live`): `200 OK`, `{"status":"ok"}`, header `X-Request-ID` UUIDv7, log JSON `component.started` (`LULUS`).
- **Pemeriksaan tertunda:** GitHub Actions CI & `golangci-lint`/`govulncheck`/`gitleaks` belum dijalankan di runner GitHub (branch belum di-push).
- **Keputusan:** `database/sql` murni tanpa GORM ([ADR-0002](../../design/adr/ADR-0002-database-sql-murni-tanpa-gorm.md)); `github.com/gofiber/fiber/v3 v3.1.0` (memerlukan Go ≥ 1.25, berjalan dengan toolchain `go1.26.11`).
- **Risiko terbuka:** Windows Defender dapat mengunci sementara `*.test.exe` di `%TEMP%` pada `go test` paralel; perlu dipantau saat jumlah paket bertambah.
- **Tugas berikutnya:** **Task 3 (`ANT-02a`)** — Domain minimum, kontrak `ExecutionError`, registry `email.send` + `webhook.deliver`, dan canonicalizer JSON (§27.7) dengan fixture `docs/examples/idempotency-cases.json`.

## Milestone 1 Selesai — Tasks 3 sampai 10 (branch `feat/phase-1-m1`)

- **Tanggal dan status:** 10 Desember 2026. **Phase 1 / Milestone 1 selesai 100%** (Tasks 2–10 terverifikasi dan ter-commit per task).
- **Ringkasan commit per task (`feat/phase-1-m1` di atas `master` `a328e94`):**
  - Task 2 (`ANT-01`, `9a95ce9`): fondasi Go, `config`, `slog` JSON + redaction, `/health/live`, CI, `scripts/check.ps1`, import-boundary test.
  - Task 3 (`ANT-02a`, `a94d819`): `internal/domain` (model, state machine, `ExecutionError`, registry `email.send` + `webhook.deliver`, canonicalizer JSON §27.7 lulus seluruh 8 kasus fixture `idempotency-cases.json`).
  - Task 4 (`ANT-02b`, `53bab48`): migrasi `000001–000005` up/down, `deployments/Dockerfile`, `deployments/docker-compose.yml`, dan **spike pembuktian MySQL 8.4** (lock-wait expiry race, `UTC_TIMESTAMP(3)` pasca-lock, batas milidetik `T-1ms`/`T`/`T+1ms`).
  - Task 5 (`1c44c46`): `internal/platform/credentials`, repository `clients` & `api_keys` murni `database/sql` (`ADR-0002`), `AdminUnitOfWork`, `administration.Service`, `cmd/admin` CLI (+ `seed` khusus `APP_ENV=local`).
  - Task 6 (`4ed72ae`): `AuthenticateAPIKey` (constant-time + dummy compare, fail-closed `503`), `LocalTokenBucketLimiter` (pre-auth IP + per-client), middleware `Auth`/`RequireScope`/`PreAuthIPRateLimit`/`ClientRateLimit`, matriks §27.6.
  - Task 7 (`ANT-03`, `c8f3284`): `CreateJob` + `JobRepository`/`OutboxRepository`/`AttemptRepository` murni `database/sql`, transaksi `READ COMMITTED`, global watermark sebelum lock `clients`, dedup + `409`, kuota client `429`, atomic job + outbox `available_at = UTC_TIMESTAMP(3)`, 6-goroutine concurrent dedup, rollback tanpa false `job.accepted`, dan seluruh 8 kasus `idempotency-cases.json` pada MySQL 8.4 nyata.
  - Task 8 (`86dbd5e`): `GetJob`, `ListJobs`, `GetJobAttempts` dengan isolasi `client_id` ketat (lintas client → `404`), redaksi error, dan verifikasi indeks `EXPLAIN` (`idx_jobs_client_created`, `idx_jobs_client_status`, `idx_jobs_client_queue_status_created`) pada MySQL 8.4.
  - Task 9 (`1d1fe92`): DTO final (`Location`, `Idempotency-Replayed: true`, `/attempts` array datar, `422 details`, `413 PAYLOAD_TOO_LARGE` JSON envelope), `/health/ready` (MySQL + draining + Redis degraded), `/metrics` Prometheus, wiring penuh `cmd/api`, Swaggo (`docs/docs.go`, `docs/swagger.{json,yaml}` dari `swag@v1.16.6`), dan sinkronisasi `docs/reference/api.md`.
  - Task 10 (commit penutup): `tests/integration/http_e2e_test.go`, `scripts/smoke-m1.ps1`, perbaikan `Dockerfile` (`CMD` bukan `ENTRYPOINT` agar `make seed` berjalan bersih), serta penutupan gerbang M1.
- **Perintah nyata yang dijalankan & hasil:**
  - `powershell -ExecutionPolicy Bypass -File scripts/check.ps1` (`gofmt`, `go vet`, 11 paket unit test, 11 paket `-race`, `go build -trimpath` `api` + `admin`): **LULUS**.
  - `go test -tags=integration ./tests/integration/... -v -count=1` (MySQL 8.4 Testcontainers: spike, migrasi up/down, admin, `CreateJob` + 8 kasus fixture, `QueryJobs` + `EXPLAIN`, E2E HTTP lintas client): **LULUS** (7/7 suite, `72.1s`).
  - `swag@v1.16.6 init` + `git diff --exit-code docs/docs.go docs/swagger.json docs/swagger.yaml`: **LULUS** (`SWAG_CHECK_EXIT=0`).
  - `powershell -ExecutionPolicy Bypass -File scripts/smoke-m1.ps1 -Teardown` (build image Docker multi-stage, boot `mysql` → `migrate` → `api`, `/app/admin seed`, `POST /api/v1/jobs` `202` + `Location`, `GET /api/v1/jobs/:id` `queued`, `GET /swagger/doc.json` `200`, teardown): **LULUS**.
  - Pemeriksaan tautan relatif Markdown: **277 tautan, 0 rusak (`LULUS`)**.
- **Pemeriksaan tertunda:** GitHub Actions CI (`golangci-lint`, `govulncheck`, `gitleaks`) belum dijalankan di runner GitHub karena branch `feat/phase-1-m1` belum di-push.
- **Keputusan baru:** dicatat di [decisions.md](decisions.md) (`ExecutionError`, `BodyLimit` + middleware `413` JSON envelope, `Dockerfile` memakai `CMD ["/app/api"]`).
- **Risiko terbuka:** Worker & Redis Streams dispatcher belum ada di M1 (job berhenti di status `queued` sesuai target M1); `go test -p 1` dipakai di `scripts/check.ps1` untuk menghindari lock temp Windows Defender.
- **Tugas berikutnya:** **Milestone 2 (M2-1)** — Adapter Redis Streams (`go-redis/v9`, `XGROUP CREATE 0 MKSTREAM`, decoder 5 field v1) + loop `dispatcher` di `cmd/maintenance`.

## Milestone 2 Selesai — M2-1 & M2-2 (branch `feat/phase-2-m2`)

- **Tanggal dan status:** 15 Desember 2026. **Phase 2 / Milestone 2 selesai 100%** (eksekusi end-to-end Core MVP `email.send` dan `webhook.deliver` dari HTTP API → MySQL Outbox → Dispatcher → Redis Streams → Worker → Mock Services → MySQL `completed` + `job_attempts`).
- **Ringkasan perubahan (`feat/phase-2-m2` di atas `master` `0758747`):**
  - **M2-1 (`ff021a0`) — Redis Streams & Outbox Dispatcher:**
    - Menambahkan dependensi terpin `github.com/redis/go-redis/v9@v9.7.3` (terverifikasi `go mod verify`).
    - `internal/application/ports/{stream,dispatcher,worker}.go`: encoder/decoder 5 field wajib Redis v1 (`event_id`, `job_id`, `queue`, `enqueue_seq`, `schema_version`), port `StreamPublisher`, `StreamConsumer`, `OutboxStore`, `JobExecutionStore`, `JobHandler` (nol impor infra — lulus `import_boundary_test.go`).
    - `internal/adapters/outbound/redisstreams/client.go`: `XGROUP CREATE ... 0 MKSTREAM` (`BUSYGROUP` aman tanpa reset cursor), `XADD`, `XREADGROUP` dengan pemulihan `NOGROUP` otomatis saat runtime, `XACK`, `XLEN`.
    - `internal/adapters/outbound/mysql/outbox_store.go`: pure `database/sql` (`ADR-0002`), `ClaimNext` (`FOR UPDATE OF o SKIP LOCKED` + post-lock `UTC_TIMESTAMP(3)` + lease token unik per claim), guarded `MarkPublished`/`MarkRetry` (`ErrOutboxLeaseLost`), dan `ObserveStats`.
    - `internal/application/dispatcher/service.go`, `cmd/maintenance/main.go`, `internal/bootstrap/maintenance.go`: loop dispatcher dengan backoff publish 1s–60s, `/metrics` (`antriaga_outbox_pending`, `antriaga_outbox_oldest_pending_seconds`, `antriaga_queue_depth`, `antriaga_redis_publish_errors_total`), `/health/live`, dan `/health/ready` pada `METRICS_ADDR`.
    - `internal/domain/retry_policy.go`: exponential backoff + uniform jitter + `Retry-After` cap (§9.4).
  - **M2-2 — Worker Runtime, Handlers, Mock Services & Compose E2E:**
    - `internal/adapters/outbound/mysql/execution_store.go`: pure `database/sql` `JobExecutionStore` dengan urutan lock ketat (`jobs` → `job_attempts`), `UTC_TIMESTAMP(3)` pasca-lock, klasifikasi §8.4 (`ClaimOutcomeSafeAck` vs `KeepPending` vs `Claimed`), `Heartbeat`, serta `FinishCompleted`/`FinishRetry`/`FinishDead` dengan guard `lease_expires_at > db_now` (`ErrLostLease`).
    - `internal/application/worker/{handler_registry,service}.go`: bounded concurrency semaphore (`XREADGROUP COUNT <= available_slots`), heartbeat + pembatalan context handler saat `ErrLostLease`, panic recovery (`worker.handler_panic`), `UNSUPPORTED_PAYLOAD_VERSION_ON_WORKER` retryable terbatas (§30), `XACK` hanya setelah DB commit, dan graceful shutdown (`inflight_jobs`, `drained`, `shutdown_duration_ms`).
    - `internal/adapters/outbound/handlers/{email_handler,webhook_handler}.go`: `email.send` v1 & `webhook.deliver` v1 (HMAC-SHA256 v1 `X-Antriaga-Timestamp` + `X-Antriaga-Signature: v1=<hex>` dan pelestarian token angka JSON mentah via `json.RawMessage`).
    - `cmd/worker/main.go`, `internal/bootstrap/worker.go`, `examples/mock-mailer/main.go`, `examples/mock-webhook/main.go`: binary worker + `/metrics` (`antriaga_jobs_completed_total`, `antriaga_jobs_dead_total`, `antriaga_jobs_retried_total`, `antriaga_worker_inflight`, `antriaga_worker_available_slots`, `antriaga_worker_lease_lost_total`, `antriaga_pel_undecodable`) serta mock services idempotent + verifikasi HMAC.
    - `deployments/Dockerfile`, `deployments/docker-compose.yml` (`worker` dengan `stop_grace_period: 40s`, pool DB per service, `maintenance`, `mock-mailer`, `mock-webhook`), `Makefile`, `scripts/check.ps1`, dan `scripts/smoke-m2.ps1`.
- **Perintah nyata yang dijalankan & hasil:**
  - `powershell -ExecutionPolicy Bypass -File scripts/check.ps1` (`gofmt`, `go vet`, 15 paket unit test, 15 paket `-race`, build 6 binary `-trimpath`): **LULUS**.
  - `go test -tags=integration ./tests/integration/... -v -count=1` (MySQL 8.4 + Redis 7 Testcontainers — 14/14 suite termasuk `TestDispatcherPublishAndV1EnvelopeIntegration`, `TestDispatcherLeaseExpiryFencingIntegration`, `TestRedisRuntimeNoGroupRecoveryIntegration`, `TestM2EndToEndEmailAndWebhookPrecisionIntegration`, `TestWorkerLateHeartbeatAndFinalizeRejectedAfterLeaseExpiryIntegration`, `TestWorkerLockWaitExpiryRaceIntegration`, `TestWorkerDuplicatePublishAndSafeAckInvariantsIntegration`): **LULUS** (`89.9s`).
  - `powershell -ExecutionPolicy Bypass -File scripts/smoke-m2.ps1 -Teardown` (volume kosong → stack penuh → seed → `email.send` & `webhook.deliver` berakhir `completed`, verifikasi `attempts`, HMAC + presisi angka `9007199254740993` & `0.123456789012345678901` di `mock-webhook`, `/metrics` di `:9101` & `:9102`, teardown bersih): **LULUS**.
- **Pemeriksaan tertunda:** GitHub Actions CI (`golangci-lint`, `govulncheck`, `gitleaks`) berjalan saat branch `feat/phase-2-m2` di-push / dibuka PR.
- **Risiko terbuka:** `scheduler` (release `scheduled`/`retrying` → `queued`), `reaper` (`XPENDING`/`XCLAIM` + `XGROUP DELCONSUMER`), dan `reconciler` (`XRANGE`) belum diaktifkan di `cmd/maintenance` (cakupan Phase 3 / Milestone 3), sehingga job yang masuk status `retrying` atau ditinggalkan worker mati baru akan dipulihkan di M3.
- **Tugas berikutnya:** **Phase 3 / Milestone 3** — `scheduler` loop, `reaper` + `reconciler` dengan matriks uji race-injection §29.3, plus deliverable portofolio (demo crash 1 perintah, benchmark pembanding MySQL-only `ADR-0001`, Grafana/alert, backup/restore RPO/RTO, README portofolio).

## 2026-12-17 — Milestone 3 (Scheduler, Reaper, Reconciler & Portfolio Deliverables) (branch `feat/phase-3-m3`)

- **Tujuan dan status:** menyelesaikan loop recovery & scheduling (`cmd/maintenance`), membuktikan matriks race-injection §29.3 + §29.4 di MySQL 8.4 + Redis 7 Testcontainers, serta menyelesaikan deliverable portofolio `a`, `b`, `c`, `d`, `f`, `g`, dan `i`. **Selesai.**
- **Ringkasan perubahan (`feat/phase-3-m3` di atas `master` `216a267`):**
  - `internal/application/ports/maintenance.go`, `internal/platform/{config/config.go,logger/events.go}`: port & konfigurasi `SCHEDULER_INTERVAL`, `REAPER_INTERVAL`, `REAPER_MIN_IDLE`, `REAPER_CONSUMER_IDLE`, `RECONCILER_INTERVAL`.
  - `internal/adapters/outbound/mysql/maintenance_store.go`, `internal/adapters/outbound/redisstreams/maintenance.go`: implementasi `database/sql` murni untuk `ReleaseDueJobs`, `InspectForReaper`, `RecoverClaimedMessage`, `ListQueuedBatch`, `RepublishMissingQueued` serta `XPENDING`, `XCLAIM`, `XRANGE`, `XINFO CONSUMERS`, `XGROUP DELCONSUMER`.
  - `internal/application/{scheduler,reaper,reconciler}/service.go` + `service_test.go`, `internal/bootstrap/maintenance.go`: wiring keempat loop maintenance dalam satu proses.
  - `tests/integration/recovery_test.go`: integration & race-injection tests (§9.3, §29.3 cases 2/5/9/10/11, §29.4 reconciler, `NOGROUP` konkuren).
  - Deliverable portofolio: `scripts/demo-crash.ps1` (`a`), `cmd/loadgen/main.go` & `scripts/bench.ps1` (`b`), `README.md` (`c`), `README.en.md` (`d`), `docs/architecture/comparison-and-interview.md` (`f`), `deployments/{prometheus,grafana}/*` (`g`), dan `scripts/backup-restore-test.ps1` (`i`).
- **Perintah nyata yang dijalankan & hasil:**
  - `powershell -ExecutionPolicy Bypass -File scripts/check.ps1`: **LULUS** (18 paket unit + `-race`, import boundary, `gofmt`, `go vet`, build binary `-trimpath`).
  - `go test -tags=integration ./tests/integration/... -run "TestScheduler|TestReaper|TestReconciler" -v -count=1`: **LULUS** (`47.479s` di MySQL 8.4 + Redis 7 Testcontainers).
  - `powershell -ExecutionPolicy Bypass -File scripts/demo-crash.ps1 -Teardown`: **LULUS** (12/12 `completed`, 0 job hilang setelah `SIGKILL` worker).
  - `powershell -ExecutionPolicy Bypass -File scripts/bench.ps1 -Jobs 200`: **LULUS** — Antriaga 1w: `33.35 jps`, `p95_wait=1888 ms`, `dup_completed=0`; Antriaga 5w: `18.71 jps`, `p95_wait=3438 ms`, `dup_completed=0`; MySQL-only `SKIP LOCKED` 1w/5w: `29.44 jps` (`200` poll) / `82.92 jps` (`207` poll).
  - `powershell -ExecutionPolicy Bypass -File scripts/backup-restore-test.ps1`: **LULUS** (`clients=1`, `api_keys=3`, `jobs=427`, `job_attempts=427`, `outbox_events=427`, `dump=0.73s`, `restore/RTO=1.50s`).
- **Risiko terbuka:** `payment.capture` mock, `report.generate` + MinIO (M4), dan manual dead-job requeue (P1) tetap di luar cakupan MVP sesuai prioritas portofolio; benchmark multi-node terpisah (API/DB/Worker di host berbeda) belum dijalankan karena seluruh komponen berbagi 1 host Docker Desktop.
- **Tugas berikutnya:** Gabungkan PR `feat/phase-3-m3` ke `master`, lalu opsional lanjut ke release image GHCR (`h`) atau fitur P1/M4.

## Format entri

```text
Tanggal dan ID tugas:
Tujuan dan status:
Berkas atau commit:
Perintah yang dijalankan, hasil, dan lokasi bukti:
Pemeriksaan tertunda dan alasannya:
Keputusan yang berubah (tautan ke decisions.md):
Risiko atau blocker yang masih terbuka:
Satu tugas berikutnya dan prasyaratnya:
```

Lihat [kriteria verifikasi](verification.md), [catatan keputusan](decisions.md), dan [changelog blueprint](../../CHANGELOG.md).
