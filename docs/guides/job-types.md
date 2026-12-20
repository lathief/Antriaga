# Jenis job MVP

> Antriaga bukan generic job executor: server memetakan `(type, payload_version)` ke queue dan menolak tipe tak terdaftar. **Di Core MVP aktual (`domain.NewCoreMVPRegistry()`), hanya `email.send` (v1) dan `webhook.deliver` (v1) yang terdaftar dan dijalankan oleh worker** melalui `mock-mailer` dan `mock-webhook`. `payment.capture` dan `report.generate` masih ditunda ([backlog pasca-MVP](../post-mvp.md)) dan saat ini mengembalikan `422 UNSUPPORTED_JOB_TYPE`.

| Job Type | Queue | Status Core MVP | Purpose | Downstream |
|---|---|---|---|---|
| `email.send` | `email` | **Aktif (v1)** | Kirim email asinkron | `mock-mailer` |
| `webhook.deliver` | `webhook` | **Aktif (v1)** | Kirim event HTTP bertanda tangan HMAC | `mock-webhook` |
| `payment.capture` | `payment` | Opsional / belum terdaftar | Simulasi payment capture idempotent | Mock Payment Gateway (belum ada) |
| `report.generate` | `report` | Ditunda (M4) / belum terdaftar | Buat CSV dan simpan object key | Worker + MinIO (belum ada) |

Semua contoh ditaruh sebagai body untuk `POST /api/v1/jobs` dengan `X-API-Key` dan scope `jobs:create`.

## 1. `email.send` *(Aktif — v1)*

```json
{
  "type": "email.send", "payload_version": 1,
  "payload": {
    "to": "sample@example.com",
    "subject": "Welcome",
    "template": "welcome"
  },
  "max_attempts": 5
}
```

Validasi v1 menolak field JSON tak dikenal di dalam `payload`; `to` harus berisi `@` (tidak di awal/akhir) dan tanpa spasi; `subject` dan `template` wajib non-kosong. Worker mengirim `POST <MOCK_MAILER_URL>/send` dengan header `Idempotency-Key: email.send:<client_id>:<job_id>`, `X-Antriaga-Job-ID`, dan `X-Antriaga-Attempt`, menerima `200`/`202`, dan menyimpan hasil `{"provider":"mock-mailer","status":"sent","http_status":...,"message_id":"...","deduplicated":bool}`.

Trigger fault deterministik pada `examples/mock-mailer`: template `force_400` (permanent `400`), `force_429` (retryable `429`), `force_503` (retryable `503`), dan `slow` (simulasi lambat/timeout).

## 2. `webhook.deliver` *(Aktif — v1)*

```json
{
  "type": "webhook.deliver", "payload_version": 1,
  "payload": {
    "event": "order.completed",
    "reference_id": "ORD-10021",
    "data": { "order_id": "ORD-10021", "total": 250000 }
  }
}
```

Validasi v1 menolak field JSON tak dikenal di dalam `payload`, mewajibkan `event`, `reference_id`, serta `data` berupa JSON object (token angka mentah di dalam `data` dipertahankan hingga pengiriman). Destination webhook **bukan input URL bebas dari client**; target diset lewat `MOCK_WEBHOOK_URL`. Worker mengirim `POST <MOCK_WEBHOOK_URL>/webhook` dengan header `Idempotency-Key: webhook.deliver:<client_id>:<job_id>`, `X-Antriaga-Job-ID`, `X-Antriaga-Attempt`, `X-Antriaga-Timestamp` (Unix seconds), dan `X-Antriaga-Signature: v1=<hex(HMAC-SHA256(MOCK_WEBHOOK_SIGNING_SECRET, timestamp + "." + rawBody))>`. Hasil sukses disimpan sebagai `{"provider":"mock-webhook","status":"delivered","http_status":...,"delivery_id":"...","deduplicated":bool}`.

Trigger fault deterministik pada `examples/mock-webhook`: `event` bernilai `force.400`, `force.429`, atau `force.503`.

## 3. `payment.capture` *(Opsional — belum terdaftar di Core MVP)*

> **Status:** belum terdaftar di `domain.NewCoreMVPRegistry()` (submit mengembalikan `422 UNSUPPORTED_JOB_TYPE`). Kontrak di bawah adalah rancangan blueprint bila diaktifkan pasca-MVP.

```json
{
  "type": "payment.capture", "payload_version": 1,
  "payload": {
    "payment_id": "PAY-10092",
    "order_id": "ORD-10021",
    "amount": 250000,
    "currency": "IDR"
  }
}
```

Key downstream mock berasal dari pasangan `client_id` dan `payment_id`. Retry dengan order, nominal, dan mata uang yang sama mendapatkan hasil awal. Perubahan pada salah satu field itu dengan key yang sama memberi `409 PAYMENT_IDEMPOTENCY_CONFLICT` dari mock dan menutup attempt sebagai gagal permanen tanpa capture tambahan. Handler v1 hanya memakai mock gateway.

## 4. `report.generate` *(Ditunda M4 — belum terdaftar di Core MVP)*

> **Status:** belum terdaftar di `domain.NewCoreMVPRegistry()` dan service MinIO belum diaktifkan (submit mengembalikan `422 UNSUPPORTED_JOB_TYPE`). Kontrak di bawah adalah rancangan blueprint untuk M4 opsional.

```json
{
  "type": "report.generate", "payload_version": 1,
  "payload": {
    "report_type": "monthly_sales",
    "period": "2026-10",
    "format": "csv"
  }
}
```

Server membuat key privat per client, job, dan attempt. Payload v1 menolak `output_key`. Hasil job menyimpan metadata file dari attempt yang selesai dengan lease sah. Jangan mengirim file bytes besar dalam payload; default maksimum body 256 KiB.

## Error classification ringkas

- Payload tidak valid / unsupported type/version → ditolak saat submit atau permanent fail bila ditemukan di worker.
- HTTP 429 dan 5xx upstream / network timeout → retryable sesuai policy.
- Error 4xx selain 429 biasanya permanent, dengan pengecualian sesuai contract provider.
- Setiap job punya limit attempts; setelah habis masuk `dead`.

Selengkapnya: [Tracking Jobs](tracking-jobs.md), [API Reference](../reference/api.md).

[Kembali ke indeks dokumentasi](../README.md)
