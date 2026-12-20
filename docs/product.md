# Produk: pengguna, masalah, dan metrik sukses

> **Status:** Core MVP (M1–M3) sudah terimplementasi dan diukur secara lokal pada Docker Desktop (Windows, 7.7 GB RAM). Angka di bawah adalah hasil baseline aktual, bukan klaim kapasitas produksi.

## Pengguna

Developer layanan pemanggil (misalnya layanan notifikasi atau layanan pembayaran) yang butuh menjalankan pekerjaan latar belakang secara andal tanpa mengoperasikan antrean sendiri. Pengguna lain adalah operator yang menerbitkan API key dan memantau sistem.

## Masalah yang diselesaikan

- Request API tidak menunggu pengiriman email atau webhook.
- Job yang sudah diterima tidak hilang saat proses atau Redis restart.
- Kegagalan sementara dicoba ulang dengan batas, dan job yang gagal permanen tetap terlihat.
- Setiap client hanya melihat job miliknya.

Rincian ada di [blueprint §1.1](../SYSTEM_DESIGN.md).

## Metrik sukses dan baseline terukur

| Metrik | Target | Hasil baseline terukur |
|---|---|---|
| Waktu sampai job pertama berhasil | Hitungan menit dari clone, tiga perintah | Terverifikasi lewat `make up` → `make seed` → submit job dan `scripts/smoke-m2.ps1 -Teardown` |
| Job diterima yang hilang setelah restart atau crash | Nol | **0 job hilang** pada `scripts/demo-crash.ps1 -Teardown` (12/12 `completed` setelah 1 dari 2 worker di-`SIGKILL`) dan lulus suite integrasi `tests/integration/recovery_test.go` (lihat [deliverable portofolio](ai/implementation-plan.md#deliverable-portofolio)) |
| p95 waktu tunggu antrean | Ditetapkan setelah baseline | Terukur lewat `cmd/loadgen` (`scripts/bench.ps1 -Jobs 200`): Antriaga 1 worker `p95_wait=1888 ms` (`33.35 job/s`); 5 worker di 1 host laptop `p95_wait=3438 ms` (`18.71 job/s`, kontensi host tunggal); baseline MySQL-only 1w `p95_wait=5310 ms` / 5w `1181 ms`. Lihat [Pembanding & Wawancara](architecture/comparison-and-interview.md) |

Target numerik produksi tetap harus ditetapkan ulang pada topologi host terpisah sesuai profil beban nyata.

## Yang sengaja belum ada

Fitur berikut belum ada pada MVP dan masuk [backlog](post-mvp.md):

- Callback saat job selesai (pengguna saat ini hanya bisa polling).
- Webhook terdaftar per client (target webhook hanya dari konfigurasi server).
- Prioritas job (tidak ada kolom `priority` pada MVP).
- Cancel job dan pause queue.

[Kembali ke indeks dokumentasi](README.md)
