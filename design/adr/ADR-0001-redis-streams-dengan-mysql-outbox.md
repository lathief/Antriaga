# ADR-0001: Redis Streams dengan transactional outbox MySQL

- **Status:** diterima (terimplementasi pada Core MVP M1–M3)
- **Tanggal:** 28 November 2026 (hasil ukur diisi Desember 2026)
- **Rujukan desain:** [blueprint §23 (ADR-001 sampai ADR-003)](../../SYSTEM_DESIGN.md) dan [§9](../../SYSTEM_DESIGN.md)

## Konteks

Antriaga harus menerima job lewat HTTP tanpa kehilangan job yang sudah diterima, mendistribusikannya ke banyak worker, dan memulihkan diri saat worker atau Redis gagal. Proyek ini juga berfungsi sebagai portofolio untuk menunjukkan pola keandalan. Pilihan broker memengaruhi kompleksitas recovery dan jumlah dependensi.

## Keputusan

- **MySQL adalah sumber kebenaran** untuk job, attempt, dan outbox.
- **Redis Streams membawa notifikasi kesiapan job** ke worker lewat consumer group.
- **Transactional outbox** menjembatani commit MySQL dan `XADD` Redis, karena keduanya tidak bisa atomik.
- Delivery **at-least-once**. Duplikasi ditangani lewat fencing `enqueue_seq`, lease DB, dan idempotensi downstream.

## Konsekuensi

- Ada dua sistem yang harus dipulihkan setelah gangguan (MySQL dan Redis), sehingga recovery lebih rumit daripada satu sistem.
- Outbox menambah tabel dan proses dispatcher. Duplikat publish adalah hal normal dan harus ditahan oleh claim bersyarat.
- MySQL tetap titik tunggal kegagalan. Redis yang mati hanya menunda pengiriman.
- Setiap claim, heartbeat, dan finalisasi menulis ke MySQL. Baseline lokal (200 job, Docker Desktop 1 host) menunjukkan throughput Antriaga `33.35 job/s` (1 worker) dan `18.71 job/s` (5 worker karena kontensi host tunggal).

## Alternatif

Angka di bawah berasal dari pengukuran lokal (`cmd/loadgen`, `scripts/bench.ps1 -Jobs 200`, Windows Docker Desktop 7.7 GB RAM). Kolom opsi yang tidak diimplementasikan dibiarkan tanpa perkiraan.

| Opsi | Apa yang lebih sederhana | Apa yang hilang | Kapan lebih tepat | Angka |
|---|---|---|---|---|
| Antrean MySQL saja dengan `SELECT ... FOR UPDATE SKIP LOCKED` | Satu dependensi, satu sumber kebenaran, tanpa outbox dan dispatcher | Tidak ada consumer group atau PEL bawaan. Beban polling dan tulis semua di MySQL. Fan-out ke banyak worker terbatas oleh polling | Beban sedang, tim kecil, dan satu database sudah cukup | 1w: `29.44 job/s`, `p95_wait=5310 ms`, `200` poll; 5w: `82.92 job/s`, `p95_wait=1181 ms`, `207` poll *(Antriaga: 1w `33.35 job/s` / `p95=1888 ms`; 5w `18.71 job/s` / `p95=3438 ms`)* |
| Redis saja (Streams atau list) tanpa MySQL sebagai sumber kebenaran | Tanpa outbox dan tanpa dua sumber kebenaran | Durabilitas dan query riwayat bergantung pada persistensi Redis. Idempotensi per client dan histori attempt jadi sulit | Job boleh hilang saat Redis gagal dan riwayat tidak penting | Tidak diimplementasikan |
| Kafka atau NATS JetStream | Replikasi, retensi, dan consumer group matang | Operasi lebih berat. Retry bertahap, scheduling, dan status job per client tetap harus dibangun | Throughput tinggi, banyak konsumen berbeda, atau event streaming antar tim | Tidak diimplementasikan |
| Library siap pakai (Asynq, River) | Retry, scheduling, dan UI sudah ada dan teruji | Tidak mendemonstrasikan pola keandalan yang menjadi tujuan proyek ini | Produk nyata yang butuh job queue tanpa membangun sendiri | Tidak berlaku |

## Pembuktian (Deliverable `b` — Selesai)

**Bagian deliverable `b` di [rencana implementasi](../../docs/ai/implementation-plan.md#deliverable-portofolio).** Varian antrean MySQL-only `SKIP LOCKED` telah diukur menggunakan `cmd/loadgen` dan `scripts/bench.ps1 -Jobs 200` lalu dibandingkan dengan jalur Redis Streams Antriaga (lihat [Pembanding & Wawancara](../../docs/architecture/comparison-and-interview.md) dan [worklog](../../docs/ai/worklog.md)). Pada 1 worker di host tunggal, Antriaga lebih cepat (`33.35` vs `29.44 job/s`) dengan `p95_wait` 2.8x lebih rendah (`1888 ms` vs `5310 ms`) dan nol polling MySQL saat idle; namun pada 5 worker di satu host laptop, MySQL-only lebih tinggi throughput burst-nya (`82.92` vs `18.71 job/s`) karena tanpa hop outbox → Redis.

Keputusan terkait: [catatan keputusan](../../docs/ai/decisions.md).
