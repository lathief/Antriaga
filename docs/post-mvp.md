# Backlog Antriaga setelah MVP

> Semua item masih berupa kandidat. Prioritas mengikuti [blueprint §§31–34](../SYSTEM_DESIGN.md) dan bukti saat runtime sudah digunakan.

## Kapan backlog bisa dimulai

- Core MVP (M1–M3) sudah memenuhi [definisi selesai portofolio](ai/implementation-plan.md#prioritas-portofolio) dan kriteria relevan pada [blueprint §22](../SYSTEM_DESIGN.md#22-definition-of-done) (M4 untuk `report.generate`/MinIO bersifat opsional). Smoke test quickstart (`scripts/smoke-m2.ps1`), demo crash (`scripts/demo-crash.ps1`), latihan restore MySQL (`scripts/backup-restore-test.ps1`), dan suite integrasi recovery sudah lulus.
- Baseline lokal (`cmd/loadgen`, `scripts/bench.ps1 -Jobs 200`) sudah tercatat untuk throughput, p95 waktu tunggu job, dan recovery crash worker (lihat [Pembanding & Wawancara](architecture/comparison-and-interview.md)); `outbox_oldest_pending_seconds` dan pengujian multi-host terpisah perlu diukur sebelum optimasi jalur panas.
- Temuan yang masih mengganggu durabilitas, keamanan, atau pemulihan kembali ke prioritas inti. Catat bukti dan blocker di [worklog](ai/worklog.md).

## P1 — Operasional dan pemulihan

| Urutan | Kandidat | Ambil saat | Kriteria selesai |
|---|---|---|---|
| 1 | Retensi history dan outbox, serta trimming Redis yang aman (§32) | Pertumbuhan data mulai membebani disk, backup, atau query | Cleanup berbatch. Pending/unacked dan state yang masih dibutuhkan recovery dilindungi. Simulasi restart dan recovery tetap lulus setelah cleanup. |
| 2 | Requeue manual untuk job `dead` (§31) | Operator membutuhkan cara terkontrol untuk mengulang kegagalan yang sudah diperbaiki | Job baru tertaut ke asal, scope dan owner diperiksa, audit tercatat, request ulang tidak membuat dua job, dan kontrak idempotensi downstream diuji. |
| 3 | Runbook insiden, SLO, dan latihan gangguan Redis (§33) | Sudah ada baseline dan operator dapat mengukur backlog serta waktu pulih *(latihan restore MySQL sudah ada di `scripts/backup-restore-test.ps1`)* | Alert di `deployments/prometheus/alerts.yml` terhubung ke runbook. Latihan gangguan Redis dan target SLO/RPO/RTO produksi terdokumentasi. |
| 4 | Rotasi pepper API key (dual-verify per `pepper_version`, §27.3) | Pepper diduga bocor atau kebijakan mewajibkan rotasi berkala | Key lama tetap terverifikasi selama masa transisi. Key diterbitkan ulang dengan versi baru, versi lama dinonaktifkan, dan prosedurnya diuji pada lingkungan terisolasi. |
| 5 | Jejak penggunaan API key (`last_used_at`, diperbarui terbatas per key) | Operator perlu tahu key mana yang tidak dipakai atau mencurigakan | Kolom ditambah lewat migrasi. Pembaruan dibatasi (mis. paling sering sekali per 5 menit per key) agar tidak menambah tulis pada setiap request. Tidak dipakai sebagai sumber audit otorisasi. |

## Ditunda dari cakupan awal (keputusan portofolio)

Kontrak untuk item ini tetap ada di blueprint dan tidak dihapus. Item ini ditunda agar cakupan inti selesai dulu (lihat [Prioritas portofolio](ai/implementation-plan.md#prioritas-portofolio)).

| Kandidat | Ambil saat | Kriteria selesai |
|---|---|---|
| `report.generate` dan MinIO (§10.2, §32) | `email.send` dan `webhook.deliver` lulus E2E, demo crash berjalan, dan ada waktu untuk satu dependensi infrastruktur tambahan | Key report privat per client, job, dan attempt. Hanya attempt dengan finalisasi sah yang menerbitkan referensi hasil. Tes isolasi report antar client lulus, dan cleanup tidak menghapus file yang masih direferensikan. |
| `payment.capture` mock (opsional, bukan penundaan penuh) | Inti stabil dan ingin menunjukkan idempotensi downstream | Idempotensi per client dan `payment_id`. Tuple berbeda dengan key sama menghasilkan konflik permanen tanpa capture tambahan. Retry identik menghasilkan satu capture per client. |

## Kandidat dari review pengguna dan produk

| Kandidat | Ambil saat | Kriteria selesai |
|---|---|---|
| Callback saat job mencapai status terminal (`completed` atau `dead`) ke endpoint terdaftar | Pengguna perlu tahu hasil job tanpa polling, dan inti M1 sampai M3 sudah stabil | Callback dikirim setelah commit status terminal, dengan retry terbatas dan idempotency key yang stabil. Tanda tangan HMAC pada body, dan kegagalan callback tidak mengubah status job. Callback ganda tidak merusak penerima yang idempoten. |
| Endpoint webhook terdaftar per client lewat admin CLI | Client perlu mengirim `webhook.deliver` ke endpoint miliknya sendiri | Admin mendaftarkan URL per client (allowlist) dan secret tanda tangan per client. Client tidak pernah mengirim URL di payload. Tes SSRF menolak host internal dan redirect ke host yang tidak terdaftar. Client lain tidak dapat memakai endpoint ini. |

## Optimasi setelah pengukuran

Jangan dikerjakan sebelum hasil [deliverable b](ai/implementation-plan.md#deliverable-portofolio) (termasuk pengujian profil beban target) menunjukkan bottleneck spesifik pada jalur yang bersangkutan.

| Kandidat | Ambil saat | Kriteria selesai |
|---|---|---|
| Dispatcher dibangunkan saat commit, bukan hanya polling 500 ms | Latensi dari submit ke publish menjadi penyebab p95 waktu tunggu, atau beban polling kosong terukur mengganggu | Latensi publish turun pada pengukuran ulang. Polling tetap ada sebagai pengaman. |
| Heartbeat dibatch per worker (satu `UPDATE` untuk beberapa job) | Tulis heartbeat per detik terukur mendominasi beban MySQL | Jumlah tulis per detik turun. Guard lease dan waktu MySQL setelah lock tetap berlaku per job. |
| Memisahkan loop `maintenance` menjadi proses sendiri | Satu loop perlu diskalakan atau dijaga ketersediaannya terpisah | Kontrak tidak berubah. Beberapa instance tetap aman karena claim memakai `SKIP LOCKED`, token lease, dan recheck DB. |

## P2 — Riwayat yang dapat ditanyakan

| Kandidat | Ambil saat | Kriteria selesai |
|---|---|---|
| Durable job event timeline (§34) | Riwayat attempt dan log belum cukup untuk menjawab urutan transisi setelah insiden | Event transisi commit bersama perubahan state. Endpoint berpaginasi, terisolasi per client, dan mengikuti kebijakan retensi. Ukur tambahan volume tulis. |

Dashboard operator, cancel API, prioritas, dan perubahan broker memerlukan kasus penggunaan yang terukur serta keputusan desain terpisah. Prioritaskan tuning query, batch, dan jumlah worker ketika pengukuran menunjukkan bottleneck pada jalur yang ada.
