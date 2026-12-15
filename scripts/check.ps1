$ErrorActionPreference = "Stop"
$env:GOTOOLCHAIN = "auto"

Write-Host "==> Checking gofmt..."
$unformatted = gofmt -l .
if ($unformatted) {
    Write-Error "Unformatted Go files:`n$unformatted"
    exit 1
}

Write-Host "==> Running go vet..."
go vet ./...
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

Write-Host "==> Running unit tests..."
# -p 1 avoids occasional Windows Defender locks when cleaning up parallel *.test.exe temp dirs.
go test -p 1 ./... -count=1
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

Write-Host "==> Running race tests..."
go test -race -p 1 ./... -count=1
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

Write-Host "==> Building binaries (-trimpath)..."
if (-not (Test-Path "bin")) { New-Item -ItemType Directory -Path "bin" | Out-Null }
go build -trimpath -o bin/api.exe ./cmd/api
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
go build -trimpath -o bin/admin.exe ./cmd/admin
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
go build -trimpath -o bin/worker.exe ./cmd/worker
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
go build -trimpath -o bin/maintenance.exe ./cmd/maintenance
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
go build -trimpath -o bin/mock-mailer.exe ./examples/mock-mailer
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
go build -trimpath -o bin/mock-webhook.exe ./examples/mock-webhook
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

Write-Host "All local checks PASSED."
