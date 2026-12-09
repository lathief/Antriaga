# Catatan keputusan Antriaga

Keputusan teknis lengkap tetap berada di [blueprint §23](../../SYSTEM_DESIGN.md#23-architectural-decision-records-adr-ringkas) dan bagian yang dirujuk di bawah. Catat perubahan penting di sini ketika kontrak desain berubah, dengan tautan ke bagian blueprint yang diperbarui.

| Keputusan | Dampak implementasi | Rujukan |
|---|---|---|
| MySQL menyimpan state; Redis Streams membawa notifikasi kerja | Job immediate dan outbox commit atomik sebelum publish | Blueprint §§7–9 |
| Lease worker dan dispatcher diperiksa dengan waktu MySQL setelah lock | Hasil terlambat ditolak; claim dispatcher memiliki token sendiri | Blueprint §§9.1–9.2 |
| Rekonsiliasi queued memakai identitas publish durable | Dispatcher menyimpan Stream ID. Reconciler hanya republish setelah kehilangan dikonfirmasi Redis dan state tetap cocok | Blueprint §29.4 |
| Recovery sebelum worker claim membuat generation baru | Tidak menambah attempt. ACK setelah state durable | Blueprint §§8.4, 29.2 |
| ACK ulang pada `retrying` menghormati jadwal tersimpan | Scheduler tetap satu-satunya jalur release retry | Blueprint §§8.4, 9.3 |
| API limiter lokal dan admisi MySQL | Redis outage tidak memblokir submit selama ada kapasitas. Job terjadwal langsung masuk hitungan aktif | Blueprint §28 |
| Payload job disimpan sebagai JSON tervalidasi dalam kolom teks | Token angka webhook bertahan dari ingest hingga pengiriman | Blueprint §§7, 10 |
| Idempotensi payment mock terikat client dan payment ID | Tuple berbeda ditolak tanpa capture baru | Blueprint §10 |
| Trimming Redis menjaga batas delivery dan pending | Hanya prefix settled boleh dipotong, termasuk saat reconciler aktif | Blueprint §32 |
| Key report unik per client, job, dan attempt | Hanya attempt dengan finalisasi yang sah menerbitkan referensi hasil | Blueprint §§9.2, 10.2 |
| Insert baru dengan `scheduled_at` yang tidak lebih besar dari waktu MySQL ditolak (`422`) | Retry identik tetap menemukan job asal setelah jadwal lewat | Blueprint §§12.4, 27.7 |
| Pepper bernama `AUTH_KEY_PEPPER_B64`, digest mencatat `api_keys.pepper_version` (MVP hanya versi 1) | Rotasi pepper ditunda ke P1. Kolom sudah tersedia agar tidak butuh migrasi ulang | Blueprint §27.2, §27.3, [backlog](../post-mvp.md) |
| Outbox pertama job terjadwal memakai `enqueue_seq = 2` | Job dibuat dengan seq 1 tanpa outbox, lalu seq naik saat release | Blueprint §9.3 |
| Parser API key memakai `SplitN(key, "_", 4)` | Secret base64url boleh memuat `_` | Blueprint §27.1 |
| Bentuk respons job dan attempts ditetapkan di Task 9, sebelum handler ditulis | Keputusan field dicatat di sini lalu `api.md` diperbarui | [Rencana Task 9](implementation-plan.md) |
| Cakupan awal dipangkas: `email.send` dan `webhook.deliver` dulu, `payment.capture` opsional, `report.generate` dan MinIO ditunda | Proyek portofolio harus selesai dan dapat dibuktikan. Kontrak job type yang ditunda tetap di blueprint | [Prioritas portofolio](implementation-plan.md#prioritas-portofolio), [backlog](../post-mvp.md) |
| Demo crash satu perintah menjadi deliverable M3 | Bukti recovery yang bisa dipamerkan, bukan hanya dokumen | [Deliverable portofolio](implementation-plan.md#deliverable-portofolio-direncanakan) |
| CI nyata sejak Task 2 (bukan skeleton) | Badge CI hijau sebagai sinyal kualitas. Badge baru dipasang setelah workflow pernah lulus | [Task 2](implementation-plan.md) |
| Metrik Prometheus dasar dibangun bersama worker dan dispatcher (M2 dan M3) | Bahan untuk pengukuran dan demo, tidak menunggu M4 | [Metrik dasar](implementation-plan.md#metrik-dasar-dibangun-bersama-m2-dan-m3) |
| README portofolio dan versi Inggris dijadwalkan setelah demo dan pengukuran | Tidak ada klaim demo atau angka sebelum ada keluaran nyata | [Deliverable c dan d](implementation-plan.md#deliverable-portofolio-direncanakan) |
| Bagian proses AI (§36–§44) dipindah ke [development-workflow.md](development-workflow.md) dengan nomor bagian dipertahankan. §39–§41 (daftar skill dan prompt pack) dihapus | Blueprint fokus ke desain sistem. Daftar skill dan prompt pack cepat usang | [development-workflow](development-workflow.md) |
| Requeue dead job sederhana dipertimbangkan naik ke MVP, diputuskan di akhir M3 | Kelengkapan operasi dead job, bergantung pada waktu | [Opsi requeue](implementation-plan.md#opsi-requeue-dead-job-sederhana-ke-mvp) |
| Hitungan admisi global berbatas (`LIMIT n+1` atau setara) | Menghindari scan seluruh job aktif pada tiap submit | [Task 7](implementation-plan.md) |
| Seluruh adapter MySQL memakai `database/sql` murni + `go-sql-driver/mysql` tanpa GORM | Satu pola transaksi/UoW, urutan lock dan pembacaan `UTC_TIMESTAMP(3)` setelah lock 100% eksplisit, tanpa overhead ORM | [ADR-0002](../../design/adr/ADR-0002-database-sql-murni-tanpa-gorm.md), [Task 7](implementation-plan.md) |
| Grace period platform di atas `WORKER_SHUTDOWN_GRACE` (mis. 40s) | Bawaan Compose 10s dan Kubernetes 30s membuat worker di-SIGKILL sebelum drain | [Deployment](../operations/deployment.md#grace-period-shutdown) |
| Total koneksi MySQL = proses × pool, harus di bawah `max_connections` | Lima worker dengan pool 30 sudah 150 koneksi | [Deployment](../operations/deployment.md#kapasitas-koneksi-mysql) |
| `METRICS_ADDR` per binary non-API untuk `/metrics` dan liveness | Worker dan proses lain perlu probe dan metrik | [Konfigurasi](../reference/configuration.md), [Monitoring](../operations/monitoring.md) |
| MySQL dicatat sebagai titik tunggal kegagalan, RPO dan RTO ditetapkan setelah pengukuran | Mencegah klaim ketersediaan yang tidak terukur | [Deployment](../operations/deployment.md#ketersediaan-dan-titik-tunggal) |
| ADR-0001 dan halaman produk | Menjelaskan alasan arsitektur, pembanding, pengguna, dan metrik sukses | [ADR-0001](../../design/adr/ADR-0001-redis-streams-dengan-mysql-outbox.md), [produk](../product.md) |
| Seed lokal untuk quickstart | Mempercepat waktu ke job pertama, khusus lokal | [Task 4](implementation-plan.md), [quickstart](../getting-started/quickstart.md) |
| `Location`, penanda replay, field respons, dan error validasi per field ditetapkan di Task 9 | Keputusan dicatat sebelum handler ditulis | [Task 9](implementation-plan.md) |
| Callback saat selesai dan webhook terdaftar per client masuk backlog | Fitur dari review pengguna, bukan MVP | [Backlog](../post-mvp.md) |
| Scheduler, dispatcher, dan reaper berjalan dalam satu proses `maintenance`. Service Compose: `api`, `worker`, `maintenance`. Nilai `component` log tidak berubah | Operasi lebih sederhana tanpa mengurangi nilai. Beberapa instance aman karena claim `SKIP LOCKED`, token lease, dan recheck DB. `maintenance` tidak menunggu Redis | Blueprint §4.2, §18 |
| Kolom `priority` dan `last_used_at` tidak dibuat di MVP. `pepper_version` hanya kolom tanpa logika dual-verify | Tidak mengirim fitur yang tidak dipakai. Ditambah lewat migrasi saat dibutuhkan | Blueprint §2.2, §27, [backlog](../post-mvp.md) |
| `XAUTOCLAIM` tidak dipakai di MVP | Memindahkan ownership PEL sebelum DB dapat diperiksa. Rasional tetap di §29.1 | Blueprint §29.1 |
| Pesan PEL yang tidak terbaca diperiksa ulang dengan backoff dan metrik `antriaga_pel_undecodable` | Pesan rusak tidak membebani scan reaper 15 detik | Blueprint §8.2 |
| Tes pertama Task 4 adalah spike pembuktian MySQL (lock wait, batas lease, `UTC_TIMESTAMP(3)` setelah lock) | Inti desain lease dibuktikan sebelum worker ditulis. Blueprint diperbarui bila hasil berbeda | [Task 4](implementation-plan.md) |
| Definisi selesai portofolio adalah M1 sampai M3 plus deliverable a, b, dan c. M4 opsional | Proyek selesai dan dapat dibuktikan lebih bernilai daripada cakupan lebar | [Prioritas portofolio](implementation-plan.md#prioritas-portofolio) |
| Jeda dokumen sampai Task 2 sampai 10 selesai, dan satu sumber kebenaran per topik | Mengurangi rasio dokumen terhadap kode dan inkonsistensi antar berkas | [CONTRIBUTING](../../CONTRIBUTING.md) |
| Kerangka `docs/runbooks/` dihapus. Bagian 31 sampai 34 blueprint tetap utuh (SQL `job_events`, contoh payload requeue, dan query insiden dipertahankan) | Runbook ditulis dari insiden nyata. Detail desain P1/P2 tidak hilang dari repositori | Blueprint §§31–34 |
| Template task dan format handoff punya satu sumber (`task-template.md` dan `worklog.md`). `development-workflow.md` hanya menaut | Satu sumber kebenaran per topik | [development-workflow](development-workflow.md) |
| Varian antrean MySQL saja wajib diukur sebagai pembanding | Alasan memilih Redis Streams harus dibuktikan dengan angka | [ADR-0001](../../design/adr/ADR-0001-redis-streams-dengan-mysql-outbox.md) |
| Core MVP diselaraskan di semua dokumen: `email.send` & `webhook.deliver` wajib (M1–M3), `payment.capture` opsional, `report.generate`/MinIO di M4 opsional | Menghilangkan kontradiksi antara `SYSTEM_DESIGN.md`/`AGENTS.md`/`post-mvp.md` dan `implementation-plan.md` | Blueprint §2.1, §21–§22, [AGENTS](../../AGENTS.md), [backlog](../post-mvp.md) |
| Indeks `jobs` diperbaiki: `idx_jobs_client_queue_status_created (client_id, queue, status, created_at)` menggantikan `idx_jobs_queue_status_created`, plus `idx_jobs_status_id (status, id)` | Mendukung filter `GET /jobs?queue=...` per client dan cursor scan reconciler §29.4 tanpa full scan | Blueprint §7.2 |
| Kontrak HMAC `webhook.deliver` v1 dikunci: `MOCK_WEBHOOK_SIGNING_SECRET`, `X-Antriaga-Timestamp`, `X-Antriaga-Signature: v1=<hex>` | Menghilangkan ambiguitas signing antara worker dan `mock-webhook` | Blueprint §10.2, §18.2, [konfigurasi](../reference/configuration.md) |
| Pre-auth per-IP rate limiter (`API_PREAUTH_RATE_LIMIT_PER_IP_RPS=50`) di depan auth middleware; cek watermark global sebelum row lock `clients` di `CreateJob` | Mencegah DB flood ke `api_keys` dari request tanpa key valid dan memperpendek durasi lock baris `clients` | Blueprint §27.4, §28.2, [Task 6–7](implementation-plan.md) |
| Kontrak HTTP dikunci sebelum coding: `Location`, `Idempotency-Replayed: true` pada `202`, `/attempts` array datar `{"data":[...]}`, `422` `details`, katalog `error.code` baku, `Retry-After` delta-seconds, skema `/health/*`, dan semantik `allowed_job_types` (`NULL`=all, `[]`=none, array=allowlist → `403 JOB_TYPE_NOT_ALLOWED`) | Menghilangkan ketidakpastian DTO/header/error code sebelum Task 5–9 | Blueprint §10.1, §12.3–§12.5, [API](../reference/api.md), [Errors](../reference/errors.md) |
| Operasional & recovery dikunci: `XGROUP DELCONSUMER` di `reaper` untuk consumer mati, Redis `--maxmemory-policy noeviction`, MySQL `UTC` + `READ-COMMITTED` + pool DB per service + `stop_grace_period: 40s`, `payload_version` mismatch di worker = retryable bounded `UNSUPPORTED_PAYLOAD_VERSION_ON_WORKER` + WARN, `gitleaks` di CI | Menutup celah operasional dan ambiguitas rolling deploy sebelum migrasi & Compose dibuat | Blueprint §8.3, §18.3, §20.1, §30, [deployment](../operations/deployment.md) |

Untuk entri baru, catat keputusan, alasan, konsekuensi untuk API/schema/tes, dan rujukan ke perubahan. Bukti eksekusi per tugas masuk ke [worklog](worklog.md).
