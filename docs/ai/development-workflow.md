# Alur kerja pengembangan dengan AI agent

> Dipindah dari `SYSTEM_DESIGN.md` bagian 36–44 karena bukan desain sistem. **Nomor bagian dipertahankan** agar rujukan lama (mis. §37.3, §42.3, §43) tetap cocok. Rujukan `§` lain tanpa tautan (mis. §9, §27, §29) merujuk ke [SYSTEM_DESIGN.md](../../SYSTEM_DESIGN.md). Bagian 39–41 (daftar skill pihak ketiga, skill lokal, dan prompt pack) dihapus karena cepat usang dan bukan bagian kontrak proyek.

Aturan agen ada di [AGENTS.md](../../AGENTS.md). Bukti kerja dicatat di [worklog](worklog.md).

---

## 36. AI-Assisted Development / Vibe Coding: Operating Model (P0 untuk proses kerja)

Bagian 36–44 adalah **notes operasional untuk AI coding agent** (ChatGPT/Codex, Claude Code, Cursor, Copilot, atau agent lain). *Vibe coding* pada sistem antrean terdistribusi harus tetap **spec-driven, reviewable, dan test-driven**. Kemudahan membuat kode tidak boleh mengorbankan invariants pada Bagian 6–9, 16, 27–30.

### 36.1 Urutan sumber kebenaran

Saat agent mendapat instruksi yang bertentangan, gunakan urutan ini:

1. **Keamanan, data nyata, dan persetujuan operator** (jangan menjalankan aksi destruktif tanpa approval).
2. **Keputusan arsitektur yang disetujui** dalam dokumen v4 + ADR aktif.
3. **Keadaan nyata repository saat itu**: file, modul, migration yang sudah diterapkan, kontrak test yang sudah dipertahankan. Bila berbeda dengan desain, **laporkan discrepancy**; jangan diam-diam menimpa.
4. **`AGENTS.md` repository** dan checklist milestone/issue.
5. **Community Agent Skills**: saran proses/idiom, bukan izin mengganti teknologi atau semantik job.
6. Asumsi agent. Jika asumsi berdampak pada correctness/security, tulis dulu dalam plan dan minta keputusan sebelum perubahan besar.

### 36.2 Batas implementasi yang tidak boleh dilompati

| Jangan lakukan otomatis | Kenapa | Tindakan pengganti |
|---|---|---|
| Mengganti Fiber ↔ framework lain atau MySQL ↔ database lain | Mengubah kontrak desain | ADR + review eksplisit |
| Mengganti Redis Streams menjadi Redis Lists/ PubSub | Hilang consumer-group dan PEL recovery | Ikuti §8 dan §9 |
| Meng-ACK Redis sebelum commit DB yang memastikan state aman | Berpotensi kehilangan job | Unit/integration test urutan commit → ACK |
| Mengklaim exactly-once | Bertentangan dengan model delivery | Dokumentasikan at-least-once + idempotency |
| Membuat custom arbitrary executor / URL bebas | Scope dan permukaan serangan meningkat | Hanya 4 job type dan target mock server-configured |
| Menyimpan plaintext API key | Credential leakage | HMAC/key digest + secret shown once (§27) |
| Membuat giant diff lintas 15 package untuk perubahan kecil | Sulit dibuktikan benar | Vertical slice dengan acceptance test |
| Menambahkan library tanpa alasan/versi | Dependency & security drift | Jelaskan tradeoff, pin version, update `go.mod` |
| Menyatakan “tests pass” tanpa menjalankan command | False confidence | Laporkan `not run`, alasan, dan next verification |

### 36.3 Prinsip sesi dan context hygiene

- **Satu pekerjaan = satu target perilaku** dengan tes dan acceptance criteria; jangan minta agent membangun seluruh Antriaga dalam satu prompt.
- Maksimal **satu boundary arsitektur utama** per tugas (misalnya domain+usecase, adapter+integration test, atau HTTP+DTO+Swagger). Untuk perubahan lintas komponen, pecah fase.
- Setiap prompt menyertakan **scope**, **file yang relevan**, **referensi § v4**, **perilaku yang diinginkan**, **test**, dan **non-goals**.
- Saat konteks panjang/agent berganti, gunakan `docs/ai/worklog.md` dan `docs/ai/decisions.md`, bukan mengandalkan ingatan chat.
- Agent tidak boleh membuat hasil benchmarking, coverage, atau deployment status palsu. Angka baru wajib berasal dari output tool/test sungguhan.
- Review manual khusus untuk **migrations, auth, ownership query, idempotency, leases, recovery, side effects, dan cleanup**.

---

## 37. Repository Agent Rules: `AGENTS.md` dan Folder AI

`AGENTS.md` di root adalah **kontrak kerja pendek** yang selalu dapat dibaca agent, bukan pengganti blueprint 3.000+ baris. Blueprint lengkap ada di `SYSTEM_DESIGN.md`, yang dirujuk oleh `AGENTS.md`.

### 37.1 File pendukung yang disarankan

| Path | Fungsi | Kapan diperbarui |
|---|---|---|
| `AGENTS.md` | Guardrails arsitektur, DoD, security, workflow agent | Saat kebijakan development berubah |
| `SYSTEM_DESIGN.md` | System design rujukan | Hanya setelah review keputusan desain |
| `design/adr/ADR-XXXX-*.md` | Alasan keputusan/alternatif/risiko | Saat ada tradeoff/breaking change |
| `docs/ai/task-template.md` | Template ticket/prompt per vertical slice | Saat format tugas berubah |
| `docs/ai/worklog.md` | Progress dan verifikasi aktual, bukan klaim | Di akhir setiap task |
| `docs/ai/decisions.md` | Ringkasan keputusan yang belum jadi ADR | Saat keputusan dibuat |
| `.github/workflows/ci.yml` | Gates otomatis untuk membuktikan perubahan | Bersamaan dengan perubahan commands |

### 37.2 Isi `AGENTS.md` yang disarankan

Gunakan file pendamping `AGENTS.md` untuk isi lengkap. Minimal wajib mencakup:

1. Stack dan **4 job types**, non-goals, dependency direction.
2. Source of truth, outbox, DB-commit-before-XACK, lease fencing, at-least-once/idempotency.
3. Auth client-based API key, scope dan ownership; secret redaction.
4. Structured logs dan Swagger yang wajib sinkron dengan perubahan kode.
5. Working protocol: **inspect → plan → red test → minimal implementation → verification → report**.
6. Larangan perubahan destruktif dan instalasi skill/script sembarangan.

**Penting:** agent harus mengikuti `AGENTS.md` sekaligus melihat keadaan nyata repository. Jangan membuat `CLAUDE.md`, `.cursor/rules`, atau `.github/copilot-instructions.md` berisi instruksi yang saling bertentangan; jika perlu, buat file adapter singkat yang mengarah ke satu aturan kanonik `AGENTS.md`.

### 37.3 Template task singkat (`docs/ai/task-template.md`)

```markdown
# Task: <nama spesifik>
- Milestone / issue: <M1/M2/M3/M4, ticket>
- Goal: <satu perilaku yang harus bekerja>
- Referensi desain: <§X.Y, §Z>
- In scope: <file/package>
- Out of scope: <jelas>
- Invariants: <DB commit, idempotency, auth, dll>
- Acceptance tests: <nama test, edge cases>
- Migration/API/Swagger impact: <none / rincian>
- Verification commands: <perintah konkret>
- Risk and rollback: <singkat>
```

---

## 38. Workflow Perubahan Kecil: Plan → Test → Implement → Verify

### 38.1 Prosedur standar untuk agent

1. **Preflight:** baca `AGENTS.md`, bagian desain terkait, `go.mod`, package yang berubah, migrasi, test existing, dan Makefile. Jangan mengarang struktur package.
2. **Task plan:** jawab singkat “tujuan, file yang diubah, risiko correctness, test yang ditambah, non-goals”. Jika ada design mismatch, catat dan hentikan perubahan arsitektur sampai diputuskan.
3. **RED:** tulis test yang mereproduksi behavior/bug. Untuk concurrency gunakan barrier/channel/controlled fake clock; **hindari `time.Sleep()` yang membuat test flaky**.
4. **GREEN:** implementasi minimum hingga test lolos; pertahankan domain/application bebas dari Fiber/GORM/go-redis.
5. **REFACTOR:** rapikan error wrapping, penamaan Go, transaction boundaries, context propagation. Jangan mengubah behavior tanpa test.
6. **Verifikasi aktual:** jalankan pemeriksaan relevan di §42, simpan hasil perintah dan error yang terjadi; jika environment tidak punya Docker, tulis integration test **not run**, bukan *passed*.
7. **Documentation sync:** update migrasi, DTO/Swaggo, event logs, README, ADR, dan worklog jika terpengaruh.
8. **Handoff:** tulis apa yang berhasil, perubahan file, test output, risiko tersisa, dan task berikutnya yang paling kecil.

### 38.2 Pembagian task yang efektif

| Task size | Contoh yang baik | Jangan dijadikan satu task |
|---|---|---|
| S (1–3 file) | Implementasi pure backoff + table-driven tests | Seluruh retry scheduler + reaper + worker |
| M (3–8 file) | `CreateJob` use case + fake UoW + test outbox atomicity | Create API + auth + Redis + recovery + dashboard |
| M | MySQL `ClaimJob` adapter + transactional integration tests | Semua layer dari HTTP sampai mock payment |
| M | Auth middleware + principal extraction + HTTP tests | Seluruh management CLI dan key rotation dalam satu diff |
| L (pecah jadi 2–5 PR) | Crash recovery beserta lease/PEL races | Satu PR menyentuh seluruh runtime tanpa checkpoint |

Ukuran di atas pedoman review, bukan batas matematis. Jika satu behavior memerlukan file lebih banyak, tetap tulis plan dan pecah testable commits.

### 38.3 Kontrak laporan setelah task

```text
Task: <goal>
Changed files: <daftar file nyata>
Implemented: <perilaku dan batasan>
Tests added: <test dan failure scenarios>
Commands run: <perintah> -> PASS / FAIL / NOT RUN + alasan
Security check: <secrets, owner scope, privilege>
Docs changes: <Swagger, README, ADR, runbook>
Open issues: <risiko/assumptions>
Next task: <satu langkah konkret>
```

---

## 42. Verification Gates untuk AI-Assisted Development

**Perintah di bawah adalah target CI/Makefile yang harus diimplementasikan**, bukan klaim sudah tersedia atau lulus. Jangan memberi test status `PASS` sebelum menjalankannya pada repository nyata.

### 42.1 Fast loop (setiap perubahan kecil)

```bash
gofmt -w <modified-go-files>  # hanya file Go yang disentuh
go vet ./...
go test ./... -count=1
```

Untuk memeriksa formatting di CI secara non-mutating, gunakan `gofmt -l` dan fail bila output tidak kosong. Untuk perubahan concurrency:

```bash
go test -race ./... -count=1
```

**Prasyarat race detector:** platform Go/CGO/compiler mendukung `-race`. Bila tidak tersedia, catat keterbatasannya dan pastikan gate dijalankan pada CI yang cocok sebelum merge.

### 42.2 Extended loop (setiap PR yang menyentuh adapter/runtime)

| Perubahan | Bukti wajib sebelum merge |
|---|---|
| Domain/use case | Unit tests + table-driven negative paths + no forbidden imports |
| MySQL adapter/migration | Testcontainers MySQL, TX rollback, `SKIP LOCKED`, migration up/down policy |
| Redis adapter/worker | Consumer group integration, duplicate message, ACK failure, slot-bound concurrency |
| Scheduler/reaper | Fault injection, lease races, idempotency, stale generation, failed DB commit |
| Auth/admin CLI | Key lifecycle tests, cross-client 404, scopes, secret redaction and expiry |
| HTTP/DTO | Fiber `app.Test`, validation, Swagger regenerated + diff check |
| Logging | Required events present, no secret/PII in events, no false success before commit |
| Release/dependency | Pin versions, `govulncheck`, secret scan, review image/deploy config |

### 42.3 Makefile contract yang sebaiknya dibuat

```makefile
# Target names are proposed; commands depend on actual repository setup.
.PHONY: fmt-check vet test test-race test-integration swag-gen swag-check build verify
fmt-check:
	@test -z "$$(gofmt -l $$(find cmd internal examples -name '*.go' -type f))"
vet:
	go vet ./...
test:
	go test ./... -count=1
test-race:
	go test -race ./... -count=1
test-integration:
	go test -tags=integration ./tests/integration/... -count=1
swag-gen:
	swag init -g cmd/api/main.go -d ./ --parseInternal -o ./docs
swag-check: swag-gen
	git diff --exit-code -- docs/
build:
	go build ./cmd/...
verify: fmt-check vet test build
```

Perhatikan: target `fmt-check` memakai `find` POSIX, dan `make` biasanya tidak terpasang di Windows. Sediakan `scripts/check.ps1` yang menjalankan `gofmt -l`, `go vet`, `go test`, dan `go build`. CI Linux memakai target Makefile di atas. `go test -race` di Windows membutuhkan `CGO_ENABLED=1` dan kompiler C (mis. MinGW-w64). Jika tidak tersedia, catat gerbang race sebagai NOT RUN lokal dan jalankan di CI. `test-integration` butuh tag/path nyata, Docker/Testcontainers, dan migrasi test. `swag-check` hanya valid jika CLI Swaggo sudah **dipin** dan generated docs dikomit. Atur error handling Makefile ketika folder `examples` belum tersedia saat Milestone 1.

### 42.4 Gate penutupan milestone

| Milestone | Blocker untuk dinyatakan selesai |
|---|---|
| M1 | Auth + owner scope; migrations & UoW; create/list/get; Swagger sinkron; rollback test |
| M2 | Actual consumer groups; bounded worker concurrency; outbox publish; success/dead E2E |
| M3 | Retry & scheduler; worker lease & recovery races; duplicate/ACK/crash E2E |
| M4 | Report output, dashboards/metrics, runbooks minimum, demo reproducible, release/security review |

**Stop condition:** jika test failure membuktikan job loss, double capture, cross-client data leak, plaintext secret, atau stale lease menimpa active job, jangan lanjut ke milestone berikutnya sebelum dibuat reproduksi dan perbaikan diverifikasi.

---

## 43. Implementation Backlog yang Cocok untuk Agent (Contoh Awal)

Untuk menjaga momentum tanpa membangun terlalu banyak sekaligus, mulailah dari task berikut:

| Urutan | Task | Acceptance minimum | Referensi |
|---:|---|---|---|
| 1 | Scaffold Go module, `cmd/*`, config, manual DI, `slog` JSON, CI skeleton | `go build ./cmd/...`, unit logger/redaction | §3–5, §16 |
| 2 | Domain Client, ApiKey, Job, JobStatus, payload versioning | State + validation tests, no infrastructure imports | §6, §27, §30 |
| 3 | Versioned SQL migrations `clients`, `api_keys`, `jobs`, `attempts`, `outbox` | MySQL Testcontainers migration smoke/rollback policy | §7, §27 |
| 4 | Admin create client & issue key (crypto/rand + HMAC) | Key shown only once, digest persisted; negative tests | §27 |
| 5 | Principal extraction, scope middleware, ownership | Invalid/revoked key denied; cross-client job `404` | §12, §27 |
| 6 | `CreateJob` application service + MySQL UoW | Job+outbox atomic, scoped idempotency, rollback test | §9.1, §11 |
| 7 | Fiber HTTP POST/GET/LIST + Swaggo | Validation, response contract, regenerated docs, HTTP tests | §12–14 |
| 8 | Redis Streams adapter + dispatcher only | `XADD` after commit, idempotent republish test | §8, §9.1 |
| 9 | Worker claim/finalize + registry + mock webhook | conditional claim, ack ordering, negative tests | §9.2, §10 |
| 10 | Scheduler, retry, crash recovery in separate PRs | fault injection and lease race matrix | §9.3–9.6, §29 |

**Catatan dependency:** urutan di atas adalah backlog awal. Bila `go build ./cmd/...` belum bisa lewat karena entrypoints belum dibuat, tulis skeleton minimal dulu, jangan menandai gate PASS secara palsu. Pengujian payment dan MinIO mengikuti milestone dalam §21, bukan blocker untuk ticket scaffolding.

---

## 44. Session Handoff dan Review Akhir (V4)

Simpan ringkasan singkat sebagai konteks untuk agent berikutnya. Contoh *format*, bukan status implementasi nyata:

```markdown
# AI Worklog — Antriaga
Updated: <UTC timestamp>
Milestone: <1–4>
Task: <satu target>

## Implemented
- <verified behavior>

## Files changed
- <real path>: <purpose>

## Verification evidence
- `go test ./... -count=1`: <PASS/FAIL/NOT RUN>
- `go test -race ./...`: <PASS/FAIL/NOT RUN>
- Integration/Testcontainers: <PASS/FAIL/NOT RUN and reason>

## Decisions and risks
- <ADR or unresolved issue>

## Next smallest task
- <exact behavior + expected tests>
```

**Quality statement:** Skill repository eksternal dapat membantu menulis kode lebih idiomatik, tetapi **tidak membuktikan** Antriaga fault-tolerant. Klaim reliability baru sah setelah fault-injection E2E, concurrent races, log/metrics, dan idempotency diukur dengan hasil nyata. V4 menambahkan proses untuk mencapai bukti tersebut tanpa memperluas scope teknis v3.
