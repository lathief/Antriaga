# Pembanding Alternatif & Jawaban Wawancara (Deliverable `f`)

Dokumen ini merangkum evaluasi trade-off arsitektur Antriaga beserta angka ukur nyata dari lingkungan lokal Docker Desktop (Windows, 7.7 GB RAM, MySQL 8.4 + Redis 7-alpine, 200 job per skenario).

## 1. Pembanding Alternatif

| Alternatif | Apa yang Lebih Sederhana | Apa yang Hilang / Konsekuensi | Kapan Alternatif Ini Lebih Tepat |
|---|---|---|---|
| **MySQL sebagai queue (`SELECT ... FOR UPDATE SKIP LOCKED`)** | Satu dependensi (hanya MySQL); tidak butuh outbox table, dispatcher, reconciler, maupun Redis PEL. | Worker harus melakukan polling DB secara berkala (dalam benchmark 200 job dengan 5 worker tercatat `207` poll queries vs Redis `XREADGROUP BLOCK` yang nol query MySQL saat idle); risiko lock contention & IOPS DB naik saat worker diskalakan atau antrean panjang. | Volume rendah–menengah (< ~50 job/detik), tim kecil yang memprioritaskan kesederhanaan operasional di atas latensi/isolasi DB. |
| **Redis saja (tanpa MySQL sebagai source of truth)** | Throughput sangat tinggi dan latensi sub-milidetik tanpa transaksi InnoDB di tiap state transition. | Tidak ada transactional outbox atomik dengan state bisnis, tidak ada riwayat attempt terstruktur & queryable per-client (`GET /jobs?status=...`), serta rentan kehilangan state/metadata saat Redis restart/eviction. | Ephemeral jobs (cache warming, fan-out notifikasi non-kritis) yang boleh hilang jika broker bermasalah. |
| **Kafka atau NATS JetStream** | Retensi log native yang kuat, partisi horizontal terkelola, replay offset bawaan tanpa PEL reaper manual. | Tambahan kompleksitas operasional cluster (ZooKeeper/KRaft untuk Kafka, quorum JetStream), serta tetap membutuhkan outbox + DB fencing jika state job harus atomik dengan transaksi SQL. | Throughput tinggi (> ribuan event/detik), event streaming multi-consumer, atau sistem yang sudah mengoperasikan Kafka/NATS. |
| **Library siap pakai (Asynq / River)** | Fitur retry, scheduler, dashboard, dan worker pool tersedia langsung dalam hitungan menit. | Kontrol penuh atas fencing token, lock ordering (`jobs → job_attempts`), validasi UTF-8/numeric token preservation, dan pembuktian mekanisme internal untuk portofolio tidak tampak eksplisit. | Proyek produksi nyata dengan jadwal rilis cepat di mana membangun engine sendiri tidak memberi nilai tambah bisnis. |

## 2. Angka Ukur Nyata (Baseline vs Antriaga)

Profil beban: `cmd/loadgen`, 200 job `email.send` per skenario pada Docker Compose lokal (MySQL 8.4 `READ COMMITTED`, Redis 7 AOF `noeviction`).

| Skenario | Workers | Throughput (job/s) | p50 Queue Wait (ms) | p95 Queue Wait (ms) | p95 E2E (ms) | Duplikasi `completed` | Catatan |
|---|---:|---:|---:|---:|---:|---:|---|
| Antriaga (MySQL + Outbox + Redis) | 1 | 33.35 | 1409.00 | 1888.00 | 1917.00 | 0 | `submit_s=3.86`, `total_s=6.00` |
| Antriaga (MySQL + Outbox + Redis) | 5 | 18.71 | 2861.00 | 3438.00 | 3459.00 | 0 | `submit_s=7.81` — kontensi CPU/MySQL di 1 host laptop lokal menurunkan throughput saat 5 container worker berjalan bersamaan |
| MySQL-only (`SKIP LOCKED`) | 1 | 29.44 | 3322.00 | 5310.00 | — | — | `total_s=6.79`, `poll_queries=200` |
| MySQL-only (`SKIP LOCKED`) | 5 | 82.92 | 1136.00 | 1181.00 | — | — | `total_s=2.41`, `poll_queries=207` — unggul di burst lokal tanpa hop Redis, namun setiap worker terus mem-poll MySQL |

**Temuan penting:** Pada skenario burst 200 job di satu mesin Docker Desktop, jalur MySQL-only `SKIP LOCKED` dengan 5 worker lebih cepat (`82.92 jps`) karena tidak ada hop outbox → Redis. Sebaliknya, pada 1 worker Antriaga lebih cepat (`33.35` vs `29.44 jps`) dengan p95 wait 2.8x lebih rendah (`1888 ms` vs `5310 ms`), dan saat idle worker Antriaga tidak membebani MySQL sama sekali.

## 3. Jawaban Wawancara Singkat

1. **Mengapa Redis Streams + Outbox MySQL, dan apa konsekuensinya?**
   - Memisahkan *durable source of truth* (MySQL InnoDB) dari *delivery transport* (Redis Streams `XREADGROUP`). Konsekuensinya ada dua sistem yang harus disinkronkan: butuh `dispatcher` (outbox), `reaper` (`XPENDING` → DB check → `XCLAIM` → DB recheck), dan `reconciler` (`XRANGE`) untuk menutup celah crash di antara commit DB dan Redis.
2. **Di mana bottleneck MySQL muncul (claim, heartbeat, finalisasi)?**
   - Setiap job immediate menyentuh MySQL minimal **5 transaksi tulis** (`CreateJob` insert + outbox, `OutboxStore.ClaimNext`, `OutboxStore.MarkPublished`, `JobExecutionStore.ClaimJob`, dan `JobExecutionStore.FinishCompleted`), di luar pembacaan auth/watermark dan heartbeat berkala untuk job berdurasi lama. Pada pengukuran lokal 5 worker di 1 host, kontensi CPU & koneksi DB langsung memperlambat submit (`3.86s` → `7.81s`).
3. **Konsekuensi row lock `clients` saat admisi (`CreateJob`)?**
   - Submit per `client_id` diserialkan singkat di transaksi `READ COMMITTED` untuk menegakkan kuota `API_MAX_OUTSTANDING_PER_CLIENT`. Pada satu tenant dengan burst tinggi, ini menjadi batas skalabilitas write per client; mitigasinya adalah sharding antrean atau kuota aproksimasi jika satu client melebihi batas transaksi per detik.
4. **Apa yang berbeda jika memakai Kafka atau NATS JetStream?**
   - Tidak perlu menulis `reaper` PEL manual untuk consumer crash dan trimming lebih natural, namun tetap perlu transactional outbox + fencing DB jika status job dan riwayat attempt harus konsisten dengan MySQL.
5. **Peran AI dan bagian yang dapat dijelaskan tanpa membaca dokumen:**
   - Arsitektur inti (`ADR-0001`, `ADR-0002` pure `database/sql`), alur transactional outbox, urutan lock `jobs → job_attempts`, fencing token + `UTC_TIMESTAMP(3)` pasca-lock, serta pemisahan `reaper` vs `reconciler` vs `scheduler` adalah keputusan desain yang dapat dijelaskan langsung dari invarian kegagalannya.
