# Deployment dan pembaruan versi

> **Status:** selaras dengan `deployments/Dockerfile`, `deployments/docker-compose.yml`, dan `Makefile` pada Core MVP (M1–M3).

## Deployment minimum

- Pisahkan proses `api`, `worker`, dan `maintenance` (empat loop dalam satu proses: `dispatcher`, `scheduler`, `reaper`, dan `reconciler`) supaya bisa direstart dan diskalakan terpisah.
- Image multi-stage pada [`deployments/Dockerfile`](../../deployments/Dockerfile) memakai `golang:1.26-alpine` (`go 1.26.12`), `migrate/migrate:v4.18.2`, dan runtime `alpine:3.21` (user non-root `antriaga`) yang memaketkan 6 binary (`/app/api`, `/app/admin`, `/app/worker`, `/app/maintenance`, `/app/mock-mailer`, `/app/mock-webhook`).
- MySQL 8.4 dengan persistent volume, `--default-time-zone=+00:00`, `--transaction-isolation=READ-COMMITTED`, `--max-connections=200` (di Compose), migration versioned, serta backup/recovery teruji.
- Redis 7+ dengan persistence (`--appendonly yes`), `--maxmemory 256mb`, `--maxmemory-policy noeviction` (agar key stream/PEL tidak ter-evict diam-diam), serta network internal; Redis adalah transport dan **bukan source of truth**.
- Mock services (`mock-mailer`, `mock-webhook`) untuk Core MVP; stack observability opsional (`prometheus` `:9090` dan `grafana` `:3000`) tersedia via `--profile obs`; MinIO (`report.generate`) dan `mock-payment` ditunda (opsional M4).
- Reverse proxy TLS, secret manager, internal metrics, access logging teredaksi, healthchecks.

## Checklist sebelum first deploy

1. Pin image/tag dependency dan version migration; review secrets di secret manager (`AUTH_KEY_PEPPER_B64` dan `MOCK_WEBHOOK_SIGNING_SECRET`).
2. Tunggu MySQL sehat. Jalankan migration `clients` → `api_keys` → `jobs` → `job_attempts` → `outbox_events`. Pada Compose, service `migrate` keluar sukses sebelum aplikasi dimulai.
3. Pastikan `AUTH_KEY_PEPPER_B64` valid dan konsisten antara API dan admin CLI di environment tersebut.
4. Jalankan API setelah migrasi selesai (`api` tetap dapat berjalan saat Redis turun dan melaporkan Redis `degraded` pada `/health/ready`, sembari tetap menjalankan limiter lokal dan admisi MySQL).
5. Jalankan `maintenance` dan `worker` setelah migrasi selesai dan Redis siap (di `deployments/docker-compose.yml`, keduanya memiliki `depends_on` pada `migrate: service_completed_successfully` dan `redis: service_healthy`; setelah berjalan, loop dispatcher/reaper/worker tetap melakukan backoff dan bootstrap ulang `NOGROUP` bila Redis restart).
6. Buat client dan key dari operator/admin CLI (`/app/admin` atau `bin/admin`) dengan scope paling kecil.
7. Jalankan quickstart smoke test (`scripts/smoke-m2.ps1`) + test isolasi antar client sebelum mengekspos API.
8. Pasang monitoring (`--profile obs` lokal atau Prometheus/Grafana eksternal) untuk memantau queue/outbox/dead/lease/ACK error dan alert.

## Scale workers

```bash
# Port worker pada Compose dipetakan ke 9102-9110:9100 (mendukung hingga 9 replica tanpa bentrok port):
docker compose -f deployments/docker-compose.yml up -d --scale worker=3
```

Worker concurrency perlu disesuaikan dengan pool DB dan kapasitas upstream. Jangan over-prefetch Redis Streams; jumlah pesan yang diambil harus tidak melebihi slot worker tersedia.

## Rolling upgrade dan payload version

1. Deploy worker baru yang mendukung versi payload lama dan baru.
2. Pastikan delayed jobs lama masih dapat diproses.
3. Setelah ready, API menerima format versi baru.
4. Tunggu backlog lama selesai atau migrasikan dengan proses eksplisit yang diuji.
5. Baru hentikan versi handler lama setelah compatibility window dan rollback plan ada.

Payload version dan Redis transport schema version adalah dua hal berbeda. **Jangan** ubah langsung job payload yang sudah diterima.

## Database migrations dan rollback

Jangan mengandalkan `AutoMigrate()` di production. Gunakan migration yang direview dan uji migrasi dua arah ketika memungkinkan. Operasi destruktif memerlukan backup dan migration plan tersendiri; beberapa schema changes tidak bisa dibalik otomatis tanpa kehilangan data.

## Shutdown dan recovery

Worker berhenti mengambil job baru, drain in-flight dalam grace period (awal 30 detik). Jika belum selesai, lease/PEL recovery melakukan pemulihan. Side effect bisa terjadi ulang; downstream idempotency wajib.

### Grace period shutdown

`WORKER_SHUTDOWN_GRACE` (default `30s`) hanya efektif jika platform memberi waktu lebih lama sebelum `SIGKILL`. Bawaan Docker Compose `stop_grace_period` adalah 10 detik, sehingga `deployments/docker-compose.yml` sudah menyetel **`stop_grace_period: 40s`** pada service `worker`. Di Kubernetes, set `terminationGracePeriodSeconds` di atas grace aplikasi (mis. `40` detik) agar drain selesai sebelum SIGKILL. Pemulihan lease tetap menutup job yang terputus, tetapi shutdown bersih mengurangi lease yang harus kedaluwarsa dulu.

## Kapasitas koneksi MySQL

Total koneksi yang mungkin dibuka sama dengan jumlah proses dikali `MYSQL_MAX_OPEN_CONNS`. Nilai itu harus berada di bawah `max_connections` MySQL, dengan sisa untuk admin dan migrasi. Default kode per proses dan konfigurasi Compose saat ini:

- MySQL Compose: `--max-connections=200`
- `api`: default `MYSQL_MAX_OPEN_CONNS=25`, `MYSQL_MAX_IDLE_CONNS=10`
- `worker`: default `MYSQL_MAX_OPEN_CONNS=15`, `MYSQL_MAX_IDLE_CONNS=5`
- `maintenance`: default `MYSQL_MAX_OPEN_CONNS=10`, `MYSQL_MAX_IDLE_CONNS=5`
- `admin`: hardcoded `5` open / `2` idle

Hitung ulang total koneksi setiap menambah replica worker atau API, lalu sesuaikan berdasarkan pengukuran beban nyata.

## Ketersediaan dan titik tunggal

MySQL adalah sumber kebenaran sekaligus titik tunggal kegagalan. Ketersediaan sistem sama dengan ketersediaan MySQL, karena `api`, `maintenance` (`dispatcher`, `scheduler`, `reaper`, `reconciler`), dan `worker` semuanya bergantung padanya. Redis yang mati hanya menunda pengiriman, sedangkan MySQL yang mati menghentikan penerimaan dan eksekusi job.

Latihan backup dan restore MySQL terotomatisasi tersedia lewat `scripts/backup-restore-test.ps1` (`make backup-restore-test`, terukur lokal `dump=0.73s`, `restore/RTO=1.50s` untuk 427 job dengan paritas baris 100%). Target RPO/SLO produksi tetap perlu ditetapkan oleh operator sesuai interval snapshot/binlog di lingkungan masing-masing.

## Backup dan data retention

Kebijakan retention/cleanup automated adalah **P1**, tetapi backup MySQL dan pembatasan disk perlu dilakukan sejak deployment pertama. Pada Redis 7, trim hanya prefix dengan bukti settled dari MySQL. Periksa posisi delivery dan batas PEL setiap group. Saat PEL kosong, pesan di atas `last-delivered-id` masih perlu dikirim. Tunda trim bila group dibentuk ulang atau bukti belum lengkap.

Referensi: [Configuration](../reference/configuration.md), [Monitoring](monitoring.md), [Troubleshooting](troubleshooting.md), [Security](security.md).

[Kembali ke indeks dokumentasi](../README.md)
