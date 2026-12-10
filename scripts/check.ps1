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
go test ./... -count=1
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

Write-Host "==> Running race tests..."
go test -race ./... -count=1
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

Write-Host "==> Building binaries (-trimpath)..."
if (-not (Test-Path "bin")) { New-Item -ItemType Directory -Path "bin" | Out-Null }
go build -trimpath -o bin/api.exe ./cmd/api
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
go build -trimpath -o bin/admin.exe ./cmd/admin
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

Write-Host "All local checks PASSED."
