# Changelog

Catatan ini memuat perubahan dokumen dan kontrak blueprint yang sudah ditulis. Entri rilis runtime dicatat setelah implementasi dan verifikasi selesai.

## Unreleased — Documentation Blueprint v4.1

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

Status runtime masih menunggu implementasi. Lihat [desain sistem](SYSTEM_DESIGN.md) untuk kontrak lengkap.
