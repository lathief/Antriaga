# Referensi API HTTP

**Base URL lokal:** `http://localhost:8080`  
**Prefix:** `/api/v1`  
**Headers:** `X-API-Key` (wajib untuk `/api/v1/*`), `Content-Type: application/json` untuk POST; `Idempotency-Key` opsional; `X-Request-ID` opsional (1–128 byte ASCII tercetak `0x21..0x7E`; bila kosong/tidak valid server membuat `req-<UUIDv7>` dan selalu mengembalikannya di header respons `X-Request-ID`).

> Spesifikasi machine-readable yang digenerate dari handler dan DTO nyata tersedia di [docs/swagger.json](../../docs/swagger.json) dan [docs/swagger.yaml](../../docs/swagger.yaml) (`swag@v1.16.6`). Swagger UI opsional pada `/swagger/index.html` saat `ENABLE_SWAGGER=true` dan harus dibatasi untuk akses operator. *(Catatan: anotasi Swaggo memakai `@BasePath /api/v1`, tetapi di router Fiber aktual `GET /health/live` dan `GET /health/ready` terpasang di root `/` tanpa prefix `/api/v1`.)*

## Endpoint MVP

| Method | Endpoint | Required scope | Response |
|---|---|---|---|
| `POST` | `/api/v1/jobs` | `jobs:create` | `202 Accepted` |
| `GET` | `/api/v1/jobs/:id` | `jobs:read` | `200 OK` atau `404` |
| `GET` | `/api/v1/jobs` | `jobs:read` | `200 OK` |
| `GET` | `/api/v1/jobs/:id/attempts` | `jobs:read` | `200 OK` atau `404` |
| `GET` | `/health/live` | Tidak perlu client key | `200 OK` (jika proses hidup) |
| `GET` | `/health/ready` | Tidak perlu client key | `200` / `503` |
| `GET` | `/metrics` | Internal network policy | `200 OK` |
| `GET` | `/swagger/*` | Internal network policy | Swagger UI jika enabled |

`GET /api/v1/jobs/:id/events` (P2), `POST /api/v1/jobs/:id/requeue` (P1), cancel dan queue control **tidak termasuk MVP**.

**Catatan kontrak aktual:**
- Kolom `priority` **tidak ada** pada skema MVP dan tidak diekspos. Prioritas job belum didukung.
- Respons `202 Accepted` memuat header `Location: /api/v1/jobs/<id>`. Replay idempoten (`Idempotency-Key` + hash sama) tetap mengembalikan `202 Accepted` dengan header `Location` yang sama dan `Idempotency-Replayed: true`.
- Header duplikat `Idempotency-Key` ditolak dengan `400 INVALID_REQUEST`; header `X-API-Key` kosong, duplikat, atau melebihi `AUTH_MAX_API_KEY_LENGTH` ditolak dengan `401 INVALID_API_KEY`.
- Respons `429 RATE_LIMITED` (pre-auth per-IP maupun per-client), `429 CLIENT_QUEUE_LIMIT_EXCEEDED` (`Retry-After: 5`), dan `503 SYSTEM_BACKPRESSURE` (`Retry-After: 10`) menyertakan header `Retry-After` (delta-seconds).
- `client.allowed_job_types`: `NULL` = semua job type terdaftar diizinkan; `[]` = tidak ada yang diizinkan; daftar non-kosong = allowlist (`403 JOB_TYPE_NOT_ALLOWED`).
- `/health/live` mengembalikan `{"status":"ok"}`. `/health/ready` mengembalikan `{"status":"ok"|"degraded"|"unavailable","dependencies":{"mysql":"ok"|"down","redis":"ok"|"degraded"}}` (`200` saat MySQL siap walau Redis `degraded`, `503` saat MySQL tidak siap atau proses sedang draining).

## `POST /api/v1/jobs`

**Headers:** `X-API-Key`, `Content-Type: application/json`; `Idempotency-Key` opsional, 1–150 byte ASCII tercetak tanpa spasi, dibandingkan case-sensitive dalam satu client. Lihat [kontrak deduplikasi](../guides/submitting-jobs.md#idempotency-key-untuk-submit).

**Body umum:**

```json
{
  "type": "email.send",
  "payload_version": 1,
  "payload": { "to":"sample@example.com", "subject":"Welcome", "template":"welcome" },
  "max_attempts": 5
}
```

Field yang didukung kontrak: `type` (required; Core MVP hanya mendaftarkan `email.send` dan `webhook.deliver`, tipe lain ditolak `422 UNSUPPORTED_JOB_TYPE`), `payload` (required), `payload_version` (default `1`), `max_attempts` (integer `1..10`, default `JOB_DEFAULT_MAX_ATTEMPTS=5`), `scheduled_at` (opsional, RFC3339/RFC3339Nano, dipotong ke UTC ms, wajib `> MySQL UTC_TIMESTAMP(3)` jika tidak ditolak `422 VALIDATION_FAILED`), dan `queue` (opsional tetapi harus cocok dengan `type`; lebih baik omit). Field top-level tidak dikenal atau kunci JSON duplikat pada kedalaman mana pun ditolak dengan `400 INVALID_REQUEST`. Ukuran raw body dibatasi `JOB_MAX_PAYLOAD_BYTES` (default `262144` byte / 256 KiB → `413 PAYLOAD_TOO_LARGE`). Token angka `webhook.deliver.data` dipertahankan melalui penyimpanan dan pengiriman. Detail masing-masing payload pada [Job Types](../guides/job-types.md).

**Respons** `202 Accepted` (dengan header `Location: /api/v1/jobs/<id>`):

```json
{
  "data": {
    "id": "019a9e11-330b-7e1e-bb8a-119511778801",
    "queue": "email",
    "type": "email.send",
    "payload_version": 1,
    "status": "queued",
    "attempts": 0,
    "max_attempts": 5,
    "created_at": "2026-11-18T05:00:00Z",
    "updated_at": "2026-11-18T05:00:00Z"
  }
}
```

Field opsional (`omitempty`) yang muncul sesuai siklus hidup job pada `data`: `scheduled_at`, `next_run_at` (terisi saat status `scheduled` atau `retrying` dan memiliki `scheduled_at`), `started_at`, `completed_at`, `result`, `error_code`, dan `error_message` (teredaksi).

HTTP `202` menandakan job dan outbox intent (untuk job langsung) sudah tersimpan secara durable. Saat Redis putus, API tetap memproses submit lewat MySQL sesuai kebijakan kapasitas. Job `scheduled`, `queued`, `retrying`, dan `processing` ikut dihitung. Kuota client menghasilkan `429`; ambang global menghasilkan `503`. Submit ulang dengan key yang sudah commit mengikuti kontrak dedup jika limiter lokal masih mengizinkan.

## `GET /api/v1/jobs/:id`

Mengembalikan satu job **milik client terautentikasi**. Status domain dapat berupa `scheduled`, `queued`, `processing`, `retrying`, `completed`, `dead`, atau `cancelled` (cancel API bukan bagian MVP). Field internal/sensitif (`lease_owner`, `lease_token`, `payload`, `request_hash`) tidak diekspos. Unknown ID dan ID milik client lain **sama-sama `404` (`JOB_NOT_FOUND`)**.

## `GET /api/v1/jobs`

Query filter yang didukung: `queue` (`email` atau `webhook`, nilai lain → `422 VALIDATION_FAILED`), `status` (`scheduled`, `queued`, `processing`, `retrying`, `completed`, `dead`, `cancelled`), `page` (default `1`; `0` jatuh ke default `1`, negatif → `422 VALIDATION_FAILED`, non-integer → `400 INVALID_REQUEST`), `limit` (default `20`; `0` jatuh ke default `20`, `> 100` atau negatif → `422 VALIDATION_FAILED`, non-integer → `400 INVALID_REQUEST`). Server **selalu** menyaring berdasarkan `client_id` dari API key.

```http
GET /api/v1/jobs?queue=email&status=dead&page=1&limit=20
```

**Respons ilustratif:**

```json
{"data": [], "meta": {"page":1, "limit":20, "total":124}}
```

## `GET /api/v1/jobs/:id/attempts`

Membaca histori percobaan eksekusi milik job client tersebut (`attempt_number`, `status`, `error_code`, `error_message` teredaksi, `started_at`, `finished_at`, `duration_ms`). Respons berbentuk array datar `{"data": [...]}` tanpa paginasi (karena `max_attempts <= 10`). Skema lengkap sesuai [swagger.json](../../docs/swagger.json).

## Error response

**Contoh envelope:**

```json
{
  "error": {
    "code": "UNSUPPORTED_JOB_TYPE",
    "message": "job type is not supported",
    "request_id": "req-019a9e11"
  }
}
```

Lihat [Errors](errors.md) untuk status code dan kebijakan retry.

## Keterbatasan dan kompatibilitas

- API versi pertama adalah `/api/v1`; breaking changes sebaiknya memerlukan versi baru atau kebijakan transisi eksplisit.
- Business `payload_version` disimpan di job; berbeda dari `schema_version` pada pesan Redis internal.
- Job side effects **at-least-once**; downstream tetap harus idempotent.
- Headers/request/response tidak boleh mengekspos secret atau payload sensitif dalam log.
- Swagger security scheme memakai header `X-API-Key`; contoh error dan scopes harus konsisten dengan middleware runtime.

[Kembali ke indeks dokumentasi](../README.md)
