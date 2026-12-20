# Berkontribusi ke Antriaga

> **Status:** Core MVP (M1–M3) sudah terimplementasi pada Go `1.26.12`, lengkap dengan `Makefile`, `scripts/check.ps1`, Docker Compose, suite tes unit/race/integrasi, serta GitHub Actions CI (`.github/workflows/ci.yml`).

## Sebelum mulai

1. Baca [README](README.md), [desain sistem](SYSTEM_DESIGN.md), dan [AGENTS.md](AGENTS.md). `AGENTS.md` berlaku untuk kontributor manusia maupun AI agent.
2. Pilih satu task dari [rencana implementasi](docs/ai/implementation-plan.md) atau [backlog pasca-MVP](docs/post-mvp.md). Gunakan [template task](docs/ai/task-template.md).
3. Perubahan arsitektur memerlukan ADR di [`design/adr/`](design/adr/ADR-0000-template.md) dan persetujuan sebelum kode.

## Alur kerja

1. Buat branch dari `master` dengan nama deskriptif, misalnya `feat/requeue-dead-job` atau `docs/fix-links`.
2. Tulis tes yang gagal dulu bila praktis, lalu implementasi minimum.
3. Satu perubahan menyentuh satu tanggung jawab. Hindari refactor, dependensi, atau skema di luar task.
4. Jalankan pemeriksaan lokal sebelum PR:
   - Windows: `powershell -ExecutionPolicy Bypass -File scripts/check.ps1` (`gofmt -l`, `go vet`, `go test`, `go test -race`, dan build 6 binary).
   - Linux/macOS (`Makefile`): `make fmt`, `make check` (`vet`, `test`, `test-race`, `build`), serta `make swag-check` bila mengubah kontrak HTTP/Swaggo.
   - Tes integrasi (memerlukan Docker): `make test-integration` (`go test -tags=integration ./tests/integration/... -v -count=1`).
   - CI GitHub Actions (`.github/workflows/ci.yml`) menjalankan 3 job otomatis: `fast` (`go mod verify`, `gofmt`, `go vet`, `go test`, `swag-check`, `go build ./cmd/...`), `race` (`go test -race`), dan `security` (`govulncheck` informatif + `gitleaks`).
5. Perbarui dokumentasi pengguna, Swaggo (`make swagger`), dan `CHANGELOG.md` bila kontrak berubah (lihat bagian pemeliharaan di `AGENTS.md`).
6. Di PR, laporkan perintah yang benar-benar dijalankan dengan hasil `LULUS`, `GAGAL`, atau `BELUM DIJALANKAN`.

## Dokumentasi

- **Satu sumber kebenaran per topik.** Kontrak ditulis di `SYSTEM_DESIGN.md` dan diverifikasi terhadap kode sumber. Dokumen lain menaut ke sana dan hanya menyalin yang dibutuhkan pembaca, supaya satu perubahan aturan tidak menyentuh banyak berkas.
- Hindari menambah dokumen baru yang tumpang tindih; catat perubahan kerja dan keputusan di `docs/ai/worklog.md`, `docs/ai/decisions.md`, dan `CHANGELOG.md`.

## Keamanan

- Jangan commit API key, pepper, password, atau `.env`.
- Laporkan kerentanan lewat [SECURITY.md](SECURITY.md), bukan issue publik.
