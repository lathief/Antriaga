# Rencana implementasi Antriaga: Milestone 1–3 & Deliverable Portofolio

> **Status aktual:** Core MVP (**Milestone 1 Tasks 1–10**, **Milestone 2**, dan **Milestone 3**) serta deliverable portofolio **`a`, `b`, `c`, `d`, `e`, `f`, `g`, dan `i`** sudah **selesai dan ter-merge ke `master`** (lihat bukti verifikasi di [worklog](worklog.md)). Yang tersisa adalah deliverable **`h`** (workflow rilis GHCR) dan kandidat [backlog pasca-MVP](../post-mvp.md). Nomor Task 1–10 dipertahankan sebagai arsip rencana & referensi `worklog.md`/`decisions.md`. Rujukan §36–§44 berada di [development-workflow.md](development-workflow.md), rujukan lain ke [SYSTEM_DESIGN.md](../../SYSTEM_DESIGN.md).

Ambil satu task pada satu waktu. Baca rujukannya, periksa kode dan migrasi yang ada, lalu cocokkan hasil dengan [matriks verifikasi](verification.md). Catat bukti dan langkah berikutnya di [worklog](worklog.md).

## Ruang lingkup

- **Dokumen:** menutup ketidaksesuaian dokumen (jenjang lengkap).
- **Review desain:** dilakukan sambil jalan per task. Temuan dicatat di `worklog.md`. Perubahan isi blueprint di luar path modul dan catatan versi hanya lewat temuan yang tercatat.
- **Kode:** seluruh Milestone 1 (fondasi Go, domain, migrasi MySQL, CreateJob dengan outbox, admin CLI, auth/scope/ownership, endpoint POST/GET/list/attempts, Swaggo).
- **Di luar cakupan:** dispatcher, Redis, worker, scheduler, reaper (M2 dan M3).

## Prioritas portofolio

Proyek ini dipakai sebagai portofolio backend middle/senior. Karena itu cakupan awal dipangkas agar proyek selesai dan dapat dibuktikan, tanpa mengubah kontrak desain di blueprint. Kontrak untuk job type yang ditunda tetap ada di blueprint dan tidak dihapus.

| Tingkat | Cakupan | Alasan |
|---|---|---|
| Inti (wajib) | `email.send`, `webhook.deliver` | Cukup menunjukkan outbox, retry, idempotensi, recovery, dan preservasi token angka |
| Opsional setelah inti stabil | `payment.capture` (mock saja) | Menunjukkan idempotensi downstream, tetapi bukan syarat demo |
| Ditunda | `report.generate` dan MinIO | Menambah satu dependensi infrastruktur dan banyak aturan (key privat, cleanup, referensi hasil) dengan sedikit konsep baru. Lihat [backlog](../post-mvp.md) |

**Urutan nilai:** M1 selesai, lalu M2 dan M3 (worker, scheduler, reaper) dengan demo crash, lalu README portofolio dengan angka nyata, baru fitur tambahan.

**Aturan bukti:** tidak ada klaim demo, status CI, atau angka ukur sebelum ada keluaran nyata. Status tiap deliverable dicatat di bagian [Deliverable portofolio](#deliverable-portofolio) dengan bukti di [worklog](worklog.md).

**Definisi selesai portofolio:** M1 sampai M3 selesai, ditambah deliverable a (demo crash), b (hasil ukur), dan c (README portofolio) — **seluruhnya sudah terpenuhi**. M4 (report, MinIO, dan pengerasan lanjutan) opsional.

## Keputusan masukan

| Hal | Keputusan |
|---|---|
| Modul Go | `github.com/lathief/Antriaga` |
| Lingkungan | Go dan Docker Desktop tersedia, jadi tes Testcontainers dijalankan |
| Versi Go | `go.mod` memakai `go 1.26.12` (Fiber `v3.7.0` dan `gofiber/contrib/v3/swaggo v1.0.20`) |
| Dependensi dipin | Fiber `v3.7.0`, `go-sql-driver/mysql v1.9.3`, `go-redis/v9 v9.7.3`, `swag v1.16.6` (`swaggo/files/v2 v2.0.2` indirect). Tidak memakai `@latest` |
| Makefile di Windows | Sediakan `scripts/check.ps1` untuk Windows; CI Linux (`.github/workflows/ci.yml`) menjalankan `gofmt -l`, `go vet`, `go test`, `swag-check`, `go build`, `go test -race`, `govulncheck`, dan `gitleaks` |
| Folder `docs/` | Dipakai bersama output Swaggo (`docs/docs.go`, `docs/swagger.{json,yaml}`). Jangan menghapus Markdown di `docs/` saat regenerasi (§45.2) |

## Poin review awal (dibuktikan lewat tes)

- Nama JSON duplikat, termasuk yang ditulis dengan escape, perlu decoder token kustom karena `encoding/json` tidak menolaknya.
- Token angka dipertahankan dengan `json.Number` atau `RawMessage`.
- Kolom `payload` memakai `MEDIUMTEXT utf8mb4_bin`. Kolom `idempotency_key` memakai `VARBINARY(150)` agar case-sensitive.
- Admisi berjalan di transaksi `READ COMMITTED` dengan urutan lock client lalu job.
- Waktu selalu dari `UTC_TIMESTAMP(3)` MySQL, bukan jam aplikasi.

## Urutan task

```mermaid
flowchart LR
    T1[T1 Dokumen] --> T2[T2 Scaffold + API live]
    T2 --> T3[T3 Domain]
    T3 --> T4[T4 Migrasi + Compose]
    T4 --> T5[T5 Credentials + Admin CLI]
    T5 --> T6[T6 Auth + Scope + Rate limit]
    T6 --> T7[T7 CreateJob + Outbox]
    T7 --> T8[T8 Get/List/Attempts]
    T8 --> T9[T9 HTTP + Swaggo]
    T9 --> T10[T10 Compose E2E + Gate M1]
    T10 -.-> M23[M2/M3 + demo crash + metrik dasar]
    M23 -.-> POR[Ukur, README portofolio, fitur tambahan]
```

Garis putus-putus adalah tahap setelah Task 10 yang belum dipecah menjadi task bernomor.

## Task 1: Perbaikan dokumen dan kerangka proyek

> **Status:** selesai dan sudah di-merge ke `master` (PR #1). Tindak lanjut review kedua dikerjakan di branch `docs/review-followup` (lihat [worklog](worklog.md)). Skrip `scripts/check.ps1` dibuat di Task 2.

- **Tujuan:** menutup ketidaksesuaian dokumen.
- **Panduan:**
  - Tambah `docs/ai/task-template.md` (template §37.3) dan `CONTRIBUTING.md`.
  - Tambah `design/adr/` dengan ADR-0000 sebagai template. (Kerangka `docs/runbooks/` sempat dibuat lalu dihapus karena folder tanpa isi terbaca sebagai janji kosong. Runbook ditulis setelah ada insiden nyata.)
  - Ganti `github.com/your-org/antriaga` menjadi `github.com/lathief/Antriaga` di `SYSTEM_DESIGN.md`.
  - Tambah catatan Go 1.26, pin `swag` v1.16.6, dan alternatif `fmt-check` untuk Windows.
  - Tambah entri `CHANGELOG.md` (documentation only).
- **Tes:** skrip pemeriksaan tautan relatif Markdown, dilaporkan PASS/FAIL.
- **Selesai ketika:** semua tautan di `README.md` dan `docs/` resolve, dan berkas yang disebut §5 dan §37 ada.

## Task 2: Fondasi Go dan proses API (ANT-01)

- **Tujuan:** modul Go dengan API minimal yang dapat dites tanpa database.
- **Panduan:**
  - Prasyarat lingkungan, periksa dan catat hasilnya di worklog sebelum menulis kode: `go version` ≥ 1.26, `docker version` (Docker Desktop berjalan), dan kompiler C (`gcc --version`) untuk `go test -race`. Jika ada yang tidak tersedia, tandai gerbang terkait NOT RUN dan lapor.
  - Setelah itu `go mod init github.com/lathief/Antriaga` dan pin dependensi.
  - Buat `cmd/api`, `internal/platform/config` (validasi dan pesan teredaksi), `internal/platform/logger` (slog JSON, redaksi, events), middleware request-id dan access log, serta `GET /health/live`.
  - Buat `Makefile`, `scripts/check.ps1`, `.golangci.yml`, `.env.example`, dan `.gitignore` (minimal `.env`, `bin/`, `coverage.out`) sebelum commit kode pertama.
  - Buat `.github/workflows/ci.yml` yang benar-benar berjalan. Implementasi aktual menjalankan 3 job (`fast`: `go mod verify`, `gofmt -l`, `go vet`, `go test`, `swag-check`, `go build -trimpath ./cmd/...`; `race`: `go test -race ./... -count=1`; `security`: `govulncheck` informatif + `gitleaks`). Tes integrasi Testcontainers dijalankan lokal lewat `make test-integration` (belum dipasang sebagai job CI).
  - Setiap proses non-API (`worker` dan `maintenance`) membuka listener `/metrics`, `/health/live`, dan `/health/ready` lewat variabel `METRICS_ADDR` (default `:9100`, terimplementasi di `internal/bootstrap/maintenance.go` dan `worker.go`).
- **Tes:** redaksi log, config invalid gagal startup tanpa membocorkan nilai, `app.Test` untuk liveness, korelasi `request_id`, dan tes batas impor (domain/application tanpa Fiber/GORM/go-redis).
- **Selesai ketika:** `go build ./cmd/...` dan `go test ./...` lulus, dan `/health/live` menjawab 200.
- **Rujukan:** §§3–5, §14.3, §16.

## Task 3: Domain minimum dan registry job (ANT-02a)

- **Tujuan:** model domain bebas infrastruktur.
- **Panduan:**
  - Buat `Client`, `APIKey`, `Job`, `JobStatus`, `Attempt`, error domain (§11.3), dan registry `(type, payload_version)` ke queue. Registry dirancang menampung empat job type, tetapi implementasi awal hanya `email.send` dan `webhook.deliver` (lihat [Prioritas portofolio](#prioritas-portofolio)).
  - Validasi payload `email.send` dan `webhook.deliver`. Validasi `payment.capture` bersifat opsional, dan `report.generate` ditunda. Job type yang belum diimplementasikan ditolak sebagai `UNSUPPORTED_JOB_TYPE`.
  - Tetapkan kontrak handler sebelum handler ditulis: `ExecutionError` membawa `Code`, `Retryable`, dan opsional `RetryAfter` (untuk HTTP 429) serta alasan permanen yang aman ditampilkan. Catat di [decisions](decisions.md).
  - Buat canonicalizer request (§27.7): tolak nama duplikat termasuk escape, urutkan nama objek, pertahankan token angka, normalisasi timestamp UTC milidetik, SHA-256 hex.
- **Tes:** table-driven memakai [fixture canonical](../examples/idempotency-cases.json) dan invarian state machine (§6.3).
- **Selesai ketika:** `go test ./internal/domain/...` lulus, termasuk semua kasus fixture.
- **Rujukan:** §§6, 10, 27.7, 30.

## Task 4: Migrasi MySQL dan bootstrap Compose (ANT-02b)

- **Tujuan:** skema dan alur `migrate` yang teruji.
- **Panduan:**
  - Buat migrasi 000001 sampai 000005 (up/down) sesuai §7 dan §27.2. Migrasi `job_events` (P2) tidak dibuat.
  - Buat `deployments/Dockerfile` (stage `builder`, `migrator`, dan runtime non-root `alpine:3.21`), `deployments/docker-compose.yml` (service inti tanpa profil + profil `obs` untuk `prometheus` & `grafana`), dan target Makefile `up`, `down`, `migrate-*`. Tag image dasar dipin (belum mencantumkan digest `@sha256:`). `.env.example` hanya berisi nilai contoh tanpa rahasia nyata.
  - Set `stop_grace_period` untuk service worker di atas `WORKER_SHUTDOWN_GRACE` (mis. `40s`). Bawaan Compose 10 detik akan mem-SIGKILL worker sebelum drain 30 detik selesai. Lihat [deployment](../operations/deployment.md#grace-period-shutdown).
  - Tambah perintah seed lokal (mis. target `make seed`) yang membuat satu client demo dan mencetak key demo sekali. Khusus lingkungan lokal, harus menolak berjalan bila `APP_ENV` bukan `local`, dan ditandai jelas bukan untuk produksi. Dikerjakan setelah admin CLI (Task 5) tersedia, dan dipakai quickstart dan smoke Task 10.
- **Tes pertama (spike pembuktian, sebelum Task 5):** buktikan perilaku MySQL 8.4 yang menjadi dasar lease (§9.2, §29.3 poin 8 dan 9). `UTC_TIMESTAMP(3)` dibaca sebagai statement terpisah setelah row lock. Transaksi yang menunggu lock menolak operasi saat expiry terlewati (`lease_expires_at <= db_now`). Batas `T-1ms`, `T`, dan `T+1ms` diperlakukan benar. Tabel minimal boleh dibuat di dalam tes. Catat hasilnya di [worklog](worklog.md). Jika perilaku berbeda dari blueprint, perbarui blueprint sebelum melanjutkan.
- **Tes (Testcontainers MySQL 8.4):**
  - Migrasi dari kosong.
  - FK dan unique menolak pelanggaran.
  - Dua client boleh memakai key dedup yang sama.
  - Outbox `(job_id, enqueue_seq)` duplikat ditolak.
  - Rollback lokal terdokumentasi dan diuji.
  - Migrasi gagal menahan startup API.
- **Selesai ketika:** `make up` menjalankan MySQL, `migrate` selesai, dan API hidup tanpa Redis.
- **Rujukan:** §§7, 18.3, 19.2.

## Task 5: Credentials dan admin CLI

- **Tujuan:** penerbitan client dan API key secara aman.
- **Panduan:**
  - Buat `internal/platform/credentials`: 32 byte `crypto/rand`, HMAC-SHA256 dengan pepper dari `AUTH_KEY_PEPPER_B64`, verifikasi `hmac.Equal`.
  - Buat use case administration dan adapter MySQL untuk `clients` dan `api_keys` dengan unit of work.
  - Buat `cmd/admin`: `clients create/list/disable` (termasuk opsi `--allowed-job-types`; `NULL` = semua job type terdaftar, `[]` = tolak semua, array non-kosong = allowlist) dan `keys create/list/rotate/revoke`. Plaintext tampil sekali, dengan opsi `--out-file` berizin 0600. Aksi CLI dicatat lewat structured JSON log teredaksi pada MVP (`admin_audit_events` di P1).
  - Tolak pepper kosong atau invalid saat startup.
- **Tes:** 1.000 key unik, hanya digest tersimpan, rotasi dan revokasi, commit gagal tidak mencetak key, dan integrasi MySQL.
- **Selesai ketika:** `keys create` menampilkan key sekali dan `keys list` hanya menampilkan metadata.
- **Rujukan:** §27.1 sampai 27.5.

## Task 6: Autentikasi, scope, ownership, rate limit

- **Tujuan:** semua `/api/v1/*` wajib berkunci dan berscope.
- **Panduan:**
  - Buat use case `AuthenticateAPIKey` (validasi bentuk, lookup `key_id`, HMAC, status, expiry, client, dummy compare), principal, serta middleware pre-auth IP rate limit (`API_PREAUTH_RATE_LIMIT_PER_IP_RPS`), `auth`, `scope`, dan `rate_limit` (token bucket lokal per client dengan `API_RATE_LIMIT_MAX_CLIENTS`).
  - Respons: 401 `INVALID_API_KEY` generik, 403 `INSUFFICIENT_SCOPE`, 503 `SERVICE_UNAVAILABLE` saat DB auth gagal (fail closed), 429 `RATE_LIMITED` (+ `Retry-After` delta-seconds).
- **Tes:** matriks §27.6 (invalid, typo, missing, revoked, expired, client disabled, scope kurang, header ganda atau terlalu panjang) dan tidak ada secret di log.
- **Selesai ketika:** endpoint percobaan terproteksi menjawab 401, 403, atau 200 sesuai key dan scope.
- **Rujukan:** §§12, 27, 28.2.

## Task 7: CreateJob, outbox, dan admisi (ANT-03)

- **Tujuan:** penerimaan job yang atomik dan idempoten.
- **Panduan:**
  - Buat use case `CreateJob` dengan dedup `(client_id, idempotency_key)` memakai hash canonical. Hash beda menghasilkan 409 `IDEMPOTENCY_CONFLICT`. Validasi `client.allowed_job_types` (`403 JOB_TYPE_NOT_ALLOWED`). Job type yang diterima mengikuti registry Task 3 (awalnya `email.send` dan `webhook.deliver`).
  - Buat unit of work di transaksi `READ COMMITTED`: cek ambang global berbatas (`503 SYSTEM_BACKPRESSURE` + `Retry-After`) **sebelum** mengambil row lock `clients`, lalu lock client → job, cek kuota `API_MAX_OUTSTANDING_PER_CLIENT` (`429 CLIENT_QUEUE_LIMIT_EXCEEDED` + `Retry-After`), lalu insert job dan outbox immediate dengan `available_at` dari `UTC_TIMESTAMP(3)`.
  - Hitungan admisi global dibuat berbatas (mis. `LIMIT n+1` dengan n = ambang, atau setara) agar tidak memindai seluruh job aktif pada tiap submit. Kuota per client sudah terbatas oleh `API_MAX_OUTSTANDING_PER_CLIENT`.
  - Seluruh repository MySQL memakai `database/sql` murni + `go-sql-driver/mysql` tanpa GORM ([ADR-0002](../../design/adr/ADR-0002-database-sql-murni-tanpa-gorm.md)) supaya satu pola UoW, urutan lock, dan pembacaan `UTC_TIMESTAMP(3)` setelah lock terlihat jelas.
  - Job `scheduled` disimpan tanpa outbox.
  - Tabrakan unique saat serentak: rollback lalu baca pemenang.
  - Log `job.accepted` hanya setelah commit.
- **Tes:**
  - Rollback saat insert outbox gagal.
  - Replay identik mengembalikan job yang sama.
  - Key sama dengan request beda menghasilkan conflict.
  - Dua request serentak menghasilkan satu job.
  - Scheduled tanpa outbox.
  - Kuota client dan global.
  - Fixture §27.7 pada MySQL nyata.
  - Tidak ada log sukses saat commit gagal.
- **Selesai ketika:** use case dari tes integrasi menghasilkan satu job dan satu outbox `pending` yang langsung due.
- **Rujukan:** §§9.1, 11, 27.7, 28.2.

## Task 8: Get, List, dan Attempts dengan isolasi client

- **Tujuan:** pembacaan data yang dibatasi pemilik.
- **Panduan:**
  - Buat use case `GetJob`, `ListJobs` (filter queue dan status whitelist, `page>=1`, `1<=limit<=100`), dan `GetJobAttempts`.
  - Repository MySQL selalu memfilter `client_id`. Job milik client lain menghasilkan `ErrJobNotFound` (404).
  - Redaksi error.
- **Tes:** lintas client untuk get, list, dan attempts, paginasi, filter invalid, dan indeks dipakai (EXPLAIN pada tes integrasi).
- **Selesai ketika:** client A tidak dapat membaca job client B dan list hanya menampilkan miliknya.
- **Rujukan:** §§12.1, 27.4.

## Task 9: Adapter HTTP, DTO, dan Swaggo

- **Tujuan:** kontrak HTTP final M1.
- **Panduan:**
  - Dokumentasi dan contoh API hanya memuat job type yang sudah diimplementasikan. Contoh `payment.capture` dan `report.generate` di `docs/guides/job-types.md` tetap berstatus rencana.
  - Buat DTO (`CreateJobRequest`, `JobResponse`, `ErrorResponse`, `AttemptResponse`), handler, router, error mapper (envelope §12.5), dan batas body 256 KiB (413).
  - Endpoint: `POST /jobs` (202), `GET /jobs`, `GET /jobs/:id`, `GET /jobs/:id/attempts`, `/health/ready` (MySQL dan draining, Redis dilaporkan degraded), `/metrics` dasar.
  - Tambah anotasi Swaggo, jalankan `swag init` dengan versi dipin tanpa menghapus Markdown di `docs/`, dan mount `/swagger/*` di balik `ENABLE_SWAGGER`.
  - **Kontrak respons yang sudah dikunci (§12.3–§12.5, `decisions.md`):**
    - Field internal/sensitif (`lease_token`, `payload`, `request_hash`) disembunyikan pada respons `GET /jobs/:id` dan `GET /jobs`.
    - Header `Location: /api/v1/jobs/<id>` pada `202 Accepted`; replay idempoten tetap `202 Accepted` dengan header `Idempotency-Replayed: true`.
    - `GET /jobs/:id/attempts` mengembalikan array datar `{"data": [...]}` tanpa paginasi.
    - Error `422` (dan `400` validasi) memakai field opsional `details: [{"field":"...","reason":"..."}]` dan katalog `error.code` baku §12.5.
    - `/health/live` (`{"status":"ok"}`) dan `/health/ready` (`{"status":"ok"|"degraded"|"unavailable","dependencies":{"mysql":...,"redis":...}}`).
    - Tidak ada kolom atau field `priority` pada MVP.
    - Kunci detail nama field tambahan `result`, `error_code`, `next_run_at`, dan item `attempts` pada DTO nyata, lalu sinkronkan `docs/reference/api.md` dan `errors.md` dengan generated Swaggo.
- **Tes:** `app.Test` per endpoint (status, header, envelope, auth, validasi), `swag-check` (`git diff --exit-code` untuk artefak generated), dan tes batas impor tetap lulus.
- **Selesai ketika:** `curl` dengan key nyata membuat dan membaca job, dan Swagger UI terbuka secara lokal.
- **Rujukan:** §§12–14, 45–47.

## Task 10: Integrasi Compose, E2E M1, dan gerbang penutupan

- **Tujuan:** membuktikan M1 dari lingkungan bersih dan menutup review desain.
- **Panduan:**
  - Lengkapi Compose dan skrip smoke yang menjalankan quickstart sampai submit dan baca, memakai seed lokal dari Task 4. Worker belum ada, jadi status tetap `queued`.
  - Target pengalaman pengguna: tiga perintah dari clone sampai job tercatat (`make up`, `make seed`, satu `curl` POST), lalu satu `curl` GET menampilkan `queued`. Setelah M2 selesai, target yang sama berakhir di `completed`.
  - Tandai bagian `docs/getting-started/*` dan README yang sudah terverifikasi dan yang masih planned.
  - Jalankan `go vet`, `go test -race ./...`, tes integrasi, `swag-check`, dan pemeriksaan tautan.
  - Rangkum temuan review desain di `worklog.md` dan `decisions.md`, tambah ADR bila ada keputusan baru, dan perbarui `CHANGELOG.md`.
- **Tes:** gerbang M1 di §42.4 (auth dan owner scope, migrasi dan unit of work, create/list/get, Swagger sinkron, tes rollback). Hasil dicatat PASS, FAIL, atau NOT RUN dengan bukti perintah nyata.
- **Selesai ketika:** dari volume kosong, `make up`, admin CLI membuat client dan key, POST job menghasilkan 202, GET job menampilkan `queued`, dan client lain mendapat 404.

## Risiko

- Tes Testcontainers membutuhkan Docker Desktop berjalan. Jika tidak, hasilnya NOT RUN.
- `make` biasanya tidak terpasang di Windows; gunakan `scripts/check.ps1` serta skrip PowerShell lain di `scripts/*.ps1`.
- `go test -race` di Windows butuh `CGO_ENABLED=1` dan kompiler C (terverifikasi lokal dengan GCC + `-p 1` untuk menghindari lock temp Windows Defender).
- Parser API key memakai `SplitN(key, "_", 4)` karena secret base64url boleh memuat `_` (sudah diuji).
- **MySQL adalah titik tunggal kegagalan.** Ketersediaan sistem sama dengan ketersediaan MySQL. Latihan backup/restore lokal sudah terukur (`dump=0.73s`, `restore/RTO=1.50s`), tetapi target RPO/RTO produksi tetap harus ditetapkan oleh operator. Lihat [deployment](../operations/deployment.md#ketersediaan-dan-titik-tunggal).
- **Cakupan pasca-MVP.** Fitur opsional/P1/P2 (`payment.capture`, `report.generate`/MinIO, manual requeue, retensi/trimming, `job_events`) dikerjakan bertahap sesuai [backlog](../post-mvp.md) tanpa mengorbankan kestabilan Core MVP.
- **Benchmark multi-host belum dilakukan.** Pengukuran lokal berjalan di 1 host Docker Desktop sehingga kontensi CPU/MySQL memengaruhi skenario 5 worker.
- **Peran AI harus dapat dijelaskan lisan.** Pastikan setiap keputusan konkurensi (lease, fencing, ACK, outbox, lock ordering) dapat dijelaskan tanpa membaca dokumen.

## Deliverable portofolio

Status deliverable per snapshot `master` saat ini (bukti lengkap di [worklog](worklog.md)):

| Kode | Deliverable | Status | Bukti selesai |
|---|---|---|---|
| a | Skrip demo crash satu perintah (`scripts/demo-crash.ps1`, `make demo-crash`) yang men-`SIGKILL` 1 dari 2 worker di tengah 12 job `webhook.deliver` | **Selesai** (M3) | `12/12 completed`, `0` job hilang (tercatat di `worklog.md`) |
| b | Load generator (`cmd/loadgen`) dan skrip benchmark (`scripts/bench.ps1`, `make bench`) untuk Antriaga 1 vs 5 worker + baseline wajib MySQL-only `SKIP LOCKED` ([ADR-0001](../../design/adr/ADR-0001-redis-streams-dengan-mysql-outbox.md)) | **Selesai** (M3) | Hasil ukur 200 job dicatat di `README.md`, `comparison-and-interview.md`, dan `worklog.md` |
| c | README portofolio (`README.md`): diagram satu layar, trade-off, 3 perintah quickstart, hasil demo & ukur nyata | **Selesai** (M3) | [`README.md`](../../README.md) |
| d | README versi bahasa Inggris (`README.en.md`); kode, event, dan komentar dalam bahasa Inggris | **Selesai** (M3) | [`README.en.md`](../../README.en.md) |
| e | Pemindahan §36–§44 ke [development-workflow.md](development-workflow.md) & penghapusan §39–§41 | **Selesai** (`docs/simplify-scope`) | Tautan 0 rusak & rujukan §36–§44 cocok |
| f | Dokumen "Pembanding alternatif" dan "Jawaban wawancara" berbasis angka ukur nyata | **Selesai** (M3) | [`docs/architecture/comparison-and-interview.md`](../architecture/comparison-and-interview.md) & [`docs/product.md`](../product.md) |
| g | Dashboard Grafana JSON (`antriaga-overview.json`), provisioning, dan alert rules (`alerts.yml`) di profil Compose `obs` | **Selesai** (M3) | `deployments/prometheus/` & `deployments/grafana/`; diverifikasi hidup (`Prometheus 200`, `Grafana 11.5.2 ok`) |
| h | Image berversi yang dipublikasikan ke GHCR pada rilis pertama, lewat workflow rilis dengan tag semver manual dan catatan rilis dari `CHANGELOG.md` | **Belum (tersisa)** | Menunggu pembuatan workflow rilis GHCR dan tag semver pertama |
| i | Skrip backup dan restore MySQL (`scripts/backup-restore-test.ps1`, `make backup-restore-test`) dengan verifikasi paritas baris per tabel | **Selesai** (M3) | 5/5 tabel cocok 100% pasca-restore (`dump=0.73s`, `restore/RTO=1.50s`) |

### Metrik dasar (terimplementasi di M2–M3)

Metrik Prometheus dasar sudah terimplementasi di `internal/platform/metrics/metrics.go` (`antriaga_jobs_created_total`, `antriaga_api_rejected_total`, `antriaga_outbox_pending`, `antriaga_outbox_oldest_pending_seconds`, `antriaga_queue_depth`, `antriaga_redis_publish_errors_total`, `antriaga_pel_undecodable`, `antriaga_jobs_completed_total`, `antriaga_jobs_dead_total`, `antriaga_jobs_retried_total`, `antriaga_worker_inflight`, `antriaga_worker_available_slots`, `antriaga_worker_lease_lost_total`, `antriaga_redis_ack_errors_total`, `antriaga_db_commit_errors_total`, serta `antriaga_api_auth_failed_total` yang sudah terdaftar di registry). Lihat [monitoring](../operations/monitoring.md).

### Opsi: requeue dead job sederhana ke MVP

**Keputusan akhir M3:** requeue manual `dead` tetap di **P1** ([backlog](../post-mvp.md)) agar Core MVP M1–M3 tetap fokus pada jalur inti yang teruji penuh.

## Setelah M1 (M2–M3 Selesai)

Milestone 2 (`feat/phase-2-m2`) dan Milestone 3 (`feat/phase-3-m3`) telah selesai diimplementasikan dan digabungkan ke `master`. Proses `cmd/maintenance` menjalankan **empat loop** dalam satu binary: `dispatcher` (dibangun di M2), serta `scheduler`, `reaper`, dan `reconciler` (dibangun di M3). Pekerjaan selanjutnya memilih dari deliverable **`h`** (rilis GHCR) atau [backlog pasca-MVP](../post-mvp.md).
