param(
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

function Invoke-Compose {
    param([string[]]$ArgsList)
    & docker compose -f $ComposeFile --env-file $EnvFile @ArgsList
    if ($LASTEXITCODE -ne 0) {
        throw "docker compose failed: $($ArgsList -join ' ')"
    }
}

try {
    if (-not (Test-Path $EnvFile)) {
        $CreatedEnv = $true
        $pepper = New-RandomBase64 32
        $webhookSecret = New-RandomBase64 32
        $content = Get-Content -Raw (Join-Path $RepoRoot ".env.example")
        $content = $content -replace "(?m)^AUTH_KEY_PEPPER_B64=.*$", "AUTH_KEY_PEPPER_B64=$pepper"
        $content = $content -replace "(?m)^MOCK_WEBHOOK_SIGNING_SECRET=.*$", "MOCK_WEBHOOK_SIGNING_SECRET=$webhookSecret"
        $content = $content -replace "(?m)^DISPATCHER_INTERVAL=.*$", "DISPATCHER_INTERVAL=200ms"
        $content = $content -replace "(?m)^REAPER_INTERVAL=.*$", "REAPER_INTERVAL=2s"
        $content = $content -replace "(?m)^REAPER_MIN_IDLE=.*$", "REAPER_MIN_IDLE=4s"
        $content = $content -replace "(?m)^WORKER_HEARTBEAT_INTERVAL=.*$", "WORKER_HEARTBEAT_INTERVAL=2s"
        $content = $content -replace "(?m)^WORKER_LEASE_TTL=.*$", "WORKER_LEASE_TTL=8s"
        $content = $content -replace "(?m)^WORKER_CONCURRENCY=.*$", "WORKER_CONCURRENCY=2"
        Set-Content -Path $EnvFile -Value $content -Encoding UTF8 -NoNewline
    }

    Write-Host "==> Starting Compose stack (2 workers, fast reaper lease=8s, min_idle=4s)..." -ForegroundColor Cyan
    Invoke-Compose -ArgsList @("up", "-d", "--scale", "worker=2", "mysql", "redis", "migrate", "api", "maintenance", "worker", "mock-mailer", "mock-webhook")

    Write-Host "==> Waiting for API health..." -ForegroundColor Cyan
    $healthy = $false
    for ($i = 0; $i -lt 45; $i++) {
        try {
            $resp = Invoke-RestMethod -Uri "http://127.0.0.1:8080/health/ready" -TimeoutSec 2
            if ($resp.status -eq "ok") { $healthy = $true; break }
        } catch {}
        Start-Sleep -Seconds 1
    }
    if (-not $healthy) { throw "API did not become ready" }

    Write-Host "==> Seeding local demo client and API key..." -ForegroundColor Cyan
    $seedOut = & docker compose -f $ComposeFile --env-file $EnvFile run --rm --no-deps api /app/admin seed
    if ($LASTEXITCODE -ne 0) { throw "admin seed failed" }
    $apiKeyLine = ($seedOut | Where-Object { $_ -like "ANTRIAGA_API_KEY=*" } | Select-Object -First 1)
    if (-not $apiKeyLine) { throw "Failed to parse ANTRIAGA_API_KEY from seed output" }
    $apiKey = $apiKeyLine.Substring("ANTRIAGA_API_KEY=".Length).Trim()

    Write-Host "==> Submitting 12 jobs..." -ForegroundColor Cyan
    $jobIDs = @()
    $ts = [DateTimeOffset]::UtcNow.ToUnixTimeMilliseconds()
    for ($i = 1; $i -le 12; $i++) {
        $headers = @{ "X-API-Key" = $apiKey; "Idempotency-Key" = "crash-demo-$ts-$i" }
        $body = @{
            type = "webhook.deliver"
            payload_version = 1
            payload = @{
                event = "order.paid"
                reference_id = "ORD-CRASH-$i"
                data = @{ order_id = $i; amount = 199.95 }
            }
        } | ConvertTo-Json -Depth 5
        $res = Invoke-RestMethod -Method Post -Uri "http://127.0.0.1:8080/api/v1/jobs" -Headers $headers -ContentType "application/json" -Body $body
        $jobIDs += $res.data.id
    }
    Write-Host "Submitted $($jobIDs.Count) jobs."

    $workers = (& docker compose -f $ComposeFile --env-file $EnvFile ps -q worker)
    $victim = ($workers | Select-Object -First 1).Trim()
    Write-Host "==> Killing worker container $victim with SIGKILL mid-flight..." -ForegroundColor Yellow
    & docker kill -s SIGKILL $victim | Out-Null

    Write-Host "==> Waiting for surviving worker + reaper to complete all 12 jobs..." -ForegroundColor Cyan
    $allDone = $false
    for ($i = 0; $i -lt 45; $i++) {
        $completed = (& docker compose -f $ComposeFile --env-file $EnvFile exec -T mysql mysql -uantriaga -plocal-password antriaga -N -e "SELECT COUNT(*) FROM jobs WHERE status='completed'").Trim()
        if ([int]$completed -ge 12) { $allDone = $true; break }
        Start-Sleep -Seconds 1
    }
    if (-not $allDone) { throw "Jobs did not all complete within timeout" }

    Write-Host "==> MySQL final job state counts:" -ForegroundColor Green
    & docker compose -f $ComposeFile --env-file $EnvFile exec -T mysql mysql -uantriaga -plocal-password antriaga -e "SELECT status, COUNT(*) AS cnt FROM jobs GROUP BY status;"

    Write-Host "==> Maintenance reaper/scheduler/reconciler logs:" -ForegroundColor Green
    & docker compose -f $ComposeFile --env-file $EnvFile logs maintenance --no-color | Select-String -Pattern "reaper\.|scheduler\.|reconciler\." | Select-Object -Last 15

    Write-Host "==> Crash demo PASSED: 0 lost jobs!" -ForegroundColor Green
}
finally {
    if ($Teardown) {
        Write-Host "==> Tearing down Compose stack..." -ForegroundColor Cyan
        & docker compose -f $ComposeFile --env-file $EnvFile down -v --remove-orphans | Out-Null
        if ($CreatedEnv -and (Test-Path $EnvFile)) { Remove-Item $EnvFile -Force }
    }
}
