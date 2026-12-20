# Instalasi dan persyaratan

> **Status:** Core MVP (M1–M3), `deployments/Dockerfile`, `deployments/docker-compose.yml`, dan `Makefile` sudah terimplementasi dan terverifikasi secara lokal.

## Kebutuhan

- Docker Engine dan Docker Compose v2, atau runtime setara
- Docker host dengan ruang untuk volume `mysql_data` dan `redis_data`
- Go `1.26.12` (jika membangun/menjalankan tes dari host lokal; lihat `go.mod`)
- `make` (atau PowerShell 5.1+ di Windows untuk skrip `scripts/*.ps1`) dan `curl` (opsional `jq`)
- **Untuk deployment non-lokal:** reverse proxy TLS, secret manager, backup MySQL, dan pembatasan akses network

## Komponen

| Service | Peran |
|---|---|
| `api` | Fiber HTTP API (`:8080`), `/health/live`, `/health/ready`, `/metrics`, Swagger (opsional) |
| `mysql` | Data durable (`clients`, `api_keys`, `jobs`, `job_attempts`, `outbox_events`) |
| `migrate` | Menjalankan migrasi `migrations/000001..000005` satu kali setelah MySQL sehat, lalu keluar |
| `redis` | Redis 7 Streams (`--appendonly yes --maxmemory-policy noeviction`) dan consumer groups |
| `worker` | Eksekusi handler `email.send` & `webhook.deliver` + `/metrics`, `/health/*` (`:9102-9110` di Compose) |
| `maintenance` | Satu proses dengan **empat loop**: `dispatcher` (transactional outbox → Redis), `scheduler` (rilis `scheduled`/`retrying`), `reaper` (`XPENDING`/`XCLAIM` + `XGROUP DELCONSUMER`), dan `reconciler` (`XRANGE` untuk job `queued`), plus `/metrics` & `/health/*` (`:9101` di Compose) |
| `mock-mailer`, `mock-webhook` | Provider demo lokal (`:18081` & `:18082` di Compose; `mock-webhook` memverifikasi HMAC-SHA256) |
| `prometheus`, `grafana` | Stack observability opsional via `--profile obs` (`:9090` & `:3000`) |

*(Catatan: `minio` dan `mock-payment` tidak termasuk di Core MVP dan ditunda ke [backlog pasca-MVP](../post-mvp.md).)*

## Menjalankan lingkungan lokal

```bash
cp .env.example .env
# Isi variabel rahasia wajib di .env (JANGAN commit .env):
# - AUTH_KEY_PEPPER_B64 (base64 random 32+ bytes; wajib untuk api & admin)
# - MOCK_WEBHOOK_SIGNING_SECRET (string acak; wajib untuk worker & mock-webhook)
make up
curl --fail http://localhost:8080/health/live
curl --fail http://localhost:8080/health/ready
```

Atau jalankan stack lengkap sekaligus smoke test otomatis di Windows PowerShell (membuat `.env` sementara dengan secret acak):

```powershell
powershell -ExecutionPolicy Bypass -File scripts/smoke-m2.ps1 -Teardown
```

Untuk menyalakan observability stack (Prometheus + Grafana) bersamaan:

```bash
docker compose -f deployments/docker-compose.yml --profile obs up -d
```

`make up` menunggu `mysql` sehat dan service `migrate` keluar sukses sebelum aplikasi berjalan. Di `deployments/docker-compose.yml`, `api` hanya bergantung pada `migrate` (dapat tetap berjalan saat Redis turun dan melaporkannya sebagai `degraded`), sedangkan `maintenance` dan `worker` bergantung pada `migrate` sekaligus `redis` sehat. Set `MYSQL_MIGRATION_URL` untuk service `migrate` di `.env`. Jika startup tertahan, periksa `docker compose -f deployments/docker-compose.yml logs migrate`.

Contoh pembuatan pepper (untuk local development saja):

```bash
openssl rand -base64 32
```

Alternatif PowerShell tanpa `openssl`:

```powershell
[Convert]::ToBase64String([Security.Cryptography.RandomNumberGenerator]::GetBytes(32))
```

Simpan hasilnya ke secret manager / env runtime dengan akses terbatas. **Jangan** memasukkan secret ke dokumentasi atau issue tracker.

## Menyiapkan kredensial

Hanya operator berwenang dapat membuat `client` dan `api_key` lewat **admin CLI** (`bin/admin` dari `make build` atau `/app/admin` di dalam container Compose). Untuk demo lokal cepat saat `APP_ENV=local`, jalankan `make seed`. Lanjutkan ke [Authentication](../guides/authentication.md), kemudian [Quickstart](quickstart.md).

## Verifikasi awal

- `/health/live` mengukur kesehatan proses; **tidak** menjamin dependency sehat
- `/health/ready` pada API menandakan MySQL siap (Redis dapat dilaporkan `degraded` saat API masih dapat menerima job ke MySQL/outbox); `/health/ready` pada `maintenance` (`:9101`) dan `worker` (`:9102`) mengembalikan `503` jika MySQL atau Redis tidak sehat
- UI Swagger (jika `ENABLE_SWAGGER=true`) tersedia pada `http://localhost:8080/swagger/index.html`; nonaktifkan atau lindungi dalam deployment publik
- API menerima `X-API-Key` untuk `/api/v1/*`; permintaan tanpa key menghasilkan `401`

## Masalah umum

Lihat [Troubleshooting](../operations/troubleshooting.md) dan [Configuration](../reference/configuration.md). Target `Makefile` lengkap (`up`, `down`, `logs`, `migrate-up`, `migrate-down`, `seed`, `check`, `demo-crash`, `bench`, `backup-restore-test`) terdefinisi di [`Makefile`](../../Makefile).

[Kembali ke indeks dokumentasi](../README.md)
