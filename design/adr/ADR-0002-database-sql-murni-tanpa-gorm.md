# ADR-0002: Menggunakan `database/sql` murni tanpa GORM untuk adapter MySQL

- **Status:** diterima
- **Tanggal:** 2026-12-05
- **Rujukan desain:** [blueprint §3, §4.3, §7.5, §23](../../SYSTEM_DESIGN.md)

## Konteks

Jalur panas Antriaga (admisi `CreateJob`, conditional claim worker, heartbeat, finalisasi attempt, scheduler, dispatcher outbox, dan reaper/reconciler) membutuhkan kontrol eksplisit atas level isolasi (`READ COMMITTED`), urutan row lock (`SELECT ... FOR UPDATE SKIP LOCKED`), pembacaan `UTC_TIMESTAMP(3)` sebagai statement terpisah *setelah* lock diperoleh, serta pemeriksaan `RowsAffected` yang presisi. Karena jalur panas sudah diputuskan memakai `database/sql` eksplisit, mempertahankan GORM hanya untuk 4–5 query CRUD sederhana (`clients`, `api_keys`, `GetJob`, `ListJobs`) menimbulkan dua pola transaksi/Unit-of-Work, dua cara mapping model, dan dependensi ORM tambahan tanpa manfaat nyata.

## Keputusan

Seluruh paket `internal/adapters/outbound/mysql` menggunakan **`database/sql` standar Go** dengan driver **`github.com/go-sql-driver/mysql`** secara seragam, tanpa GORM.

## Alternatif

| Opsi | Kelebihan | Kekurangan |
|---|---|---|
| `database/sql` murni + `go-sql-driver/mysql` | Satu pola koneksi & transaksi (`*sql.DB`/`*sql.Tx`), urutan lock dan SQL 100% eksplisit, nol magic/refleksi ORM, dependensi lebih kecil | Menulis `Scan` struct secara eksplisit pada query CRUD |
| Campuran GORM (CRUD) + `database/sql` (jalur panas) | Boilerplate sedikit lebih pendek untuk 4–5 query CRUD | Dua pola mapping/UoW, risiko SQL implisit/auto-cast GORM, dependensi lebih berat |
| `sqlx` | Mengurangi boilerplate `Scan` di atas `database/sql` | Menambah dependensi eksternal padahal jumlah tabel MVP hanya 5 |

## Konsekuensi

- **Kode & UoW:** Seluruh repository/store MySQL memakai satu pola transaksi `*sql.DB`/`*sql.Tx` (`AdminUnitOfWork` dan `CreateJobUnitOfWork` di `unit_of_work.go`, serta `BeginTx` eksplisit pada `OutboxStore`, `JobExecutionStore`, dan `MaintenanceStore`).
- **Keamanan & presisi:** Semua query tetap parameterized (`?`), teks JSON `jobs.payload` terikat langsung tanpa risiko auto-casting ORM, dan tidak ada debug SQL ORM yang perlu dimatikan.
- **Migrasi:** Tetap memakai SQL versioned lewat `golang-migrate` (tidak berubah).
- **Dokumentasi:** Referensi GORM di `SYSTEM_DESIGN.md`, `docs/ai/decisions.md`, dan `docs/ai/implementation-plan.md` diselaraskan ke `database/sql` murni.

Ringkasan keputusan yang sudah ada ada di [blueprint §23](../../SYSTEM_DESIGN.md) dan [catatan keputusan](../../docs/ai/decisions.md).
