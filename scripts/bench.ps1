param(
    [int]$Jobs = 200,
    [switch]$Teardown
)

$ErrorActionPreference = "Stop"
$RepoRoot = Resolve-Path (Join-Path $PSScriptRoot "..")
$ComposeFile = Join-Path $RepoRoot "deployments\docker-compose.yml"
$EnvFile = Join-Path $RepoRoot ".env"
$CreatedEnv = $false

function New-RandomBase64([int]$numBytes) {
    $bytes = New-Object byte[] $numBytes
    [System.Security.Cryptography.RandomNumberGenerator]::Create().GetBytes($bytes)
    return [Convert]::ToBase64String($bytes)
}

try {
    if (-not (Test-Path $EnvFile)) {
        $CreatedEnv = $true
        $pepper = New-RandomBase64 32
        $webhookSecret = New-RandomBase64 32
        $content = Get-Content -Raw (Join-Path $RepoRoot ".env.example")
        $content = $content -replace "(?m)^AUTH_KEY_PEPPER_B64=.*$", "AUTH_KEY_PEPPER_B64=$pepper"
        $content = $content -replace "(?m)^MOCK_WEBHOOK_SIGNING_SECRET=.*$", "MOCK_WEBHOOK_SIGNING_SECRET=$webhookSecret"
        $content = $content -replace "(?m)^LOG_LEVEL=.*$", "LOG_LEVEL=warn"
        $content = $content -replace "(?m)^DISPATCHER_INTERVAL=.*$", "DISPATCHER_INTERVAL=100ms"
        $content = $content -replace "(?m)^API_PREAUTH_RATE_LIMIT_PER_IP_RPS=.*$", "API_PREAUTH_RATE_LIMIT_PER_IP_RPS=5000"
        $content = $content -replace "(?m)^API_RATE_LIMIT_PER_CLIENT_RPS=.*$", "API_RATE_LIMIT_PER_CLIENT_RPS=5000"
        if ($content -notmatch "API_RATE_LIMIT_PER_CLIENT_RPS=") { $content += "`nAPI_RATE_LIMIT_PER_CLIENT_RPS=5000`n" }
        $content = $content -replace "(?m)^API_MAX_OUTSTANDING_PER_CLIENT=.*$", "API_MAX_OUTSTANDING_PER_CLIENT=20000"
        $content = $content -replace "(?m)^API_OUTSTANDING_HIGH_WATERMARK=.*$", "API_OUTSTANDING_HIGH_WATERMARK=50000"
        $content = $content -replace "(?m)^API_OUTBOX_HIGH_WATERMARK=.*$", "API_OUTBOX_HIGH_WATERMARK=50000"
        Set-Content -Path $EnvFile -Value $content -Encoding UTF8 -NoNewline
    }

    Write-Host "==> Starting Compose stack (1 worker)..." -ForegroundColor Cyan
    & docker compose -f $ComposeFile --env-file $EnvFile up -d --scale worker=1 mysql redis migrate api maintenance worker mock-mailer mock-webhook | Out-Null
    if ($LASTEXITCODE -ne 0) { throw "Compose up failed" }

    for ($i = 0; $i -lt 45; $i++) {
        try {
            $resp = Invoke-RestMethod -Uri "http://127.0.0.1:8080/health/ready" -TimeoutSec 2
            if ($resp.status -eq "ok") { break }
        } catch {}
        Start-Sleep -Seconds 1
    }

    $seedOut = & docker compose -f $ComposeFile --env-file $EnvFile run --rm --no-deps api /app/admin seed
    if ($LASTEXITCODE -ne 0) { throw "admin seed failed" }
    $apiKeyLine = ($seedOut | Where-Object { $_ -like "ANTRIAGA_API_KEY=*" } | Select-Object -First 1)
    if (-not $apiKeyLine) { throw "Failed to parse ANTRIAGA_API_KEY from seed output" }
    $apiKey = $apiKeyLine.Substring("ANTRIAGA_API_KEY=".Length).Trim()

    $dsn = "antriaga:local-password@tcp(127.0.0.1:3306)/antriaga?parseTime=true&loc=UTC"
    $env:GOTOOLCHAIN = "auto"

    Write-Host "==> Running Antriaga benchmark (1 worker, $Jobs jobs)..." -ForegroundColor Green
    & go run ./cmd/loadgen -mode=antriaga -api=http://127.0.0.1:8080 "-api-key=$apiKey" "-dsn=$dsn" "-jobs=$Jobs" -concurrency=20
    if ($LASTEXITCODE -ne 0) { throw "loadgen antriaga 1w failed" }

    Write-Host "==> Scaling to 5 workers..." -ForegroundColor Cyan
    & docker compose -f $ComposeFile --env-file $EnvFile up -d --scale worker=5 worker | Out-Null
    Start-Sleep -Seconds 3

    Write-Host "==> Running Antriaga benchmark (5 workers, $Jobs jobs)..." -ForegroundColor Green
    & go run ./cmd/loadgen -mode=antriaga -api=http://127.0.0.1:8080 "-api-key=$apiKey" "-dsn=$dsn" "-jobs=$Jobs" -concurrency=20
    if ($LASTEXITCODE -ne 0) { throw "loadgen antriaga 5w failed" }

    Write-Host "==> Running MySQL-only SKIP LOCKED baseline (1 worker, $Jobs jobs)..." -ForegroundColor Yellow
    & go run ./cmd/loadgen -mode=mysql-only "-dsn=$dsn" "-jobs=$Jobs" -concurrency=1
    if ($LASTEXITCODE -ne 0) { throw "loadgen mysql-only 1w failed" }

    Write-Host "==> Running MySQL-only SKIP LOCKED baseline (5 workers, $Jobs jobs)..." -ForegroundColor Yellow
    & go run ./cmd/loadgen -mode=mysql-only "-dsn=$dsn" "-jobs=$Jobs" -concurrency=5
    if ($LASTEXITCODE -ne 0) { throw "loadgen mysql-only 5w failed" }
}
finally {
    if ($Teardown) {
        Write-Host "==> Tearing down Compose stack..." -ForegroundColor Cyan
        & docker compose -f $ComposeFile --env-file $EnvFile down -v --remove-orphans | Out-Null
        if ($CreatedEnv -and (Test-Path $EnvFile)) { Remove-Item $EnvFile -Force }
    }
}
