# Error HTTP dan retry dari client

## Error envelope

```json
{
  "error": {
    "code": "UNSUPPORTED_JOB_TYPE",
    "message": "job type is not supported",
    "request_id": "req-019a9e11",
    "details": [
      { "field": "type", "reason": "unsupported job type" }
    ]
  }
}
```

`request_id` adalah correlation identifier untuk dukungan/debugging; tidak boleh menampilkan API key. Field `details` bersifat opsional (digunakan untuk validasi per field pada `422` dan `400`).

## Status code

| HTTP | Kode baku / kondisi | Tindakan client |
|---:|---|---|
| `400` | `INVALID_REQUEST` — Malformed JSON, nama object berulang, atau format field/header invalid | Perbaiki request |
| `401` | `INVALID_API_KEY` | Periksa key, expiry, client status; **jangan** retry tanpa memperbaiki akses |
| `403` | `INSUFFICIENT_SCOPE`, `JOB_TYPE_NOT_ALLOWED` | Minta operator memberikan scope atau izin job type; jangan eskalasi otomatis |
| `404` | `JOB_NOT_FOUND` (job tidak ada atau bukan milik client) atau `NOT_FOUND` (route tidak ditemukan) | Verifikasi path/`job_id`/client; hindari enumeration |
| `405` | `METHOD_NOT_ALLOWED` — HTTP method tidak didukung pada route tersebut | Gunakan HTTP method yang sesuai kontrak API |
| `409` | `IDEMPOTENCY_CONFLICT`, `INVALID_STATE_TRANSITION` *(disiapkan di handler untuk transisi state lanjutan)* | Pastikan request logical identik untuk key yang sama |
| `413` | `PAYLOAD_TOO_LARGE` — Body melebihi batas (`JOB_MAX_PAYLOAD_BYTES`, default 256 KiB) | Simpan file besar di object storage, kirim metadata |
| `422` | `VALIDATION_FAILED`, `UNSUPPORTED_JOB_TYPE`, `UNSUPPORTED_PAYLOAD_VERSION` | Perbaiki payload, jadwal, atau version |
| `429` | `RATE_LIMITED` atau `CLIENT_QUEUE_LIMIT_EXCEEDED` (`Retry-After: 5`) | Hormati `Retry-After` (delta-seconds); retry dengan jitter |
| `500` | `INTERNAL_ERROR` | Retry *submission* secara bounded dengan key idempotency sama |
| `503` | `SERVICE_UNAVAILABLE` (dependency/DB auth outage, tanpa `Retry-After`) atau `SYSTEM_BACKPRESSURE` (ambang global, `Retry-After: 10`) | Hormati `Retry-After` (delta-seconds) bila ada; retry *submission* secara bounded tanpa key baru |

**Catatan:** seluruh kode error di atas sudah terimplementasi pada [`router.go`](../../internal/adapters/inbound/http/router.go), [`jobs_handler.go`](../../internal/adapters/inbound/http/handlers/jobs_handler.go), dan middleware HTTP, serta terverifikasi lewat suite tes unit/E2E.

## Retry pada *client submission* berbeda dari retry pada *worker execution*

- Jika POST tidak memberi respons karena timeout, status job **belum tentu gagal**; gunakan `Idempotency-Key` sama saat mengulangi request yang **identik**.
- Retry hanya `429`, `500`, `503`, atau network timeout yang dianggap transient sesuai policy client; cap attempt/delay dan gunakan jitter.
- Jangan mengulangi `401`, `403`, `400`, `409`, `413`, atau `422` tanpa memperbaiki sebabnya.
- HTTP `202` artinya diterima; **jangan** terus mengirim POST untuk mengejar `completed`. Poll `GET /api/v1/jobs/:id` dengan interval wajar.
- Jika 429 memiliki `Retry-After`, hormati. Klien harus memiliki timeout dan circuit breaker sesuai kebutuhan.

## Kegagalan job worker

Kegagalan handler disimpan di `job_attempts`, lalu job menjadi `retrying` atau `dead`. Redelivery Redis, worker crash recovery, dan transaksi MySQL gagal **bukan** sama dengan error bisnis dari handler. Lihat [Tracking Jobs](../guides/tracking-jobs.md).

## Keamanan error

Jangan tampilkan raw provider response, SQL, Redis credentials, stacktrace, atau secret dalam error HTTP. Simpan error class dan request ID yang aman; investigasi via structured logs.

[Kembali ke indeks dokumentasi](../README.md)
