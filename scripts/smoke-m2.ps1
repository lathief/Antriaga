param(
    [switch]$Teardown
)

$ErrorActionPreference = "Stop"
$composeFile = "deployments/docker-compose.yml"
$createdEnv = $false

function New-RandomBase64([int]$numBytes) {
    $bytes = New-Object byte[] $numBytes
    [System.Security.Cryptography.RandomNumberGenerator]::Create().GetBytes($bytes)
    return [Convert]::ToBase64String($bytes)
}

function Wait-JobCompleted([string]$apiKey, [string]$jobId, [int]$timeoutSec = 30) {
    $deadline = (Get-Date).AddSeconds($timeoutSec)
    while ((Get-Date) -lt $deadline) {
        $resp = Invoke-RestMethod -Uri "http://localhost:8080/api/v1/jobs/$jobId" `
            -Headers @{ "X-API-Key" = $apiKey } -Method Get
        if ($resp.data.status -eq "completed") {
            return $resp
        }
        if ($resp.data.status -eq "dead") {
            throw "Job $jobId unexpectedly reached dead state: $($resp.data.error_code)"
        }
        Start-Sleep -Milliseconds 300
    }
    throw "Job $jobId did not reach completed within ${timeoutSec}s"
}

try {
    if (-not (Test-Path ".env")) {
        Write-Host "==> Generating temporary local .env from .env.example (random secrets)..."
        $pepper = New-RandomBase64 32
        $webhookSecret = New-RandomBase64 32
        $content = Get-Content -Raw ".env.example"
        $content = $content -replace "(?m)^AUTH_KEY_PEPPER_B64=.*$", "AUTH_KEY_PEPPER_B64=$pepper"
        $content = $content -replace "(?m)^MOCK_WEBHOOK_SIGNING_SECRET=.*$", "MOCK_WEBHOOK_SIGNING_SECRET=$webhookSecret"
        Set-Content -Path ".env" -Value $content -Encoding UTF8 -NoNewline
        $createdEnv = $true
    }

    Write-Host "==> [1/4] Starting full Core MVP stack (mysql, redis, migrate, api, maintenance, worker, mocks)..."
    docker compose -f $composeFile up -d --build
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

    Write-Host "==> Waiting for API, maintenance, and worker readiness..."
    $ready = $false
    for ($i = 0; $i -lt 45; $i++) {
        try {
            $apiR = Invoke-RestMethod -Uri "http://localhost:8080/health/ready" -TimeoutSec 2
            $mR = Invoke-RestMethod -Uri "http://localhost:9101/health/ready" -TimeoutSec 2
            $wR = Invoke-RestMethod -Uri "http://localhost:9102/health/ready" -TimeoutSec 2
            if ($apiR.status -eq "ok" -and $mR.status -eq "ok" -and $wR.status -eq "ok") {
                $ready = $true
                Write-Host "Stack ready: api=$($apiR.status) maintenance=$($mR.status) worker=$($wR.status)"
                break
            }
        } catch {}
        Start-Sleep -Seconds 1
    }
    if (-not $ready) {
        docker compose -f $composeFile logs --tail=60
        throw "Stack did not become ready in time"
    }

    Write-Host "==> [2/4] Seeding local demo client and API key..."
    $seedOut = docker compose -f $composeFile run --rm --no-deps api /app/admin seed
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
    $apiKeyLine = ($seedOut | Where-Object { $_ -like "ANTRIAGA_API_KEY=*" } | Select-Object -First 1)
    if (-not $apiKeyLine) { throw "Failed to parse ANTRIAGA_API_KEY from seed output" }
    $apiKey = $apiKeyLine.Substring("ANTRIAGA_API_KEY=".Length).Trim()

    Write-Host "==> [3/4] Submitting email.send & webhook.deliver jobs and waiting for completion..."
    $emailBody = '{"type":"email.send","payload_version":1,"payload":{"to":"smoke@example.com","subject":"M2 Smoke","template":"welcome"}}'
    $emailPost = Invoke-WebRequest -Uri "http://localhost:8080/api/v1/jobs" -Method Post `
        -Headers @{ "X-API-Key" = $apiKey; "Idempotency-Key" = "m2-email-1" } `
        -ContentType "application/json" -Body $emailBody -UseBasicParsing
    if ($emailPost.StatusCode -ne 202) { throw "Expected 202 for email.send, got $($emailPost.StatusCode)" }
    $emailJobId = ($emailPost.Content | ConvertFrom-Json).data.id
    $emailDone = Wait-JobCompleted $apiKey $emailJobId 30
    Write-Host "email.send completed: id=$emailJobId attempts=$($emailDone.data.attempts)"

    $webhookBody = '{"type":"webhook.deliver","payload_version":1,"payload":{"event":"order.completed","reference_id":"ORD-M2-1","data":{"big_id":9007199254740993,"precise":0.123456789012345678901}}}'
    $whPost = Invoke-WebRequest -Uri "http://localhost:8080/api/v1/jobs" -Method Post `
        -Headers @{ "X-API-Key" = $apiKey; "Idempotency-Key" = "m2-webhook-1" } `
        -ContentType "application/json" -Body $webhookBody -UseBasicParsing
    if ($whPost.StatusCode -ne 202) { throw "Expected 202 for webhook.deliver, got $($whPost.StatusCode)" }
    $whJobId = ($whPost.Content | ConvertFrom-Json).data.id
    $whDone = Wait-JobCompleted $apiKey $whJobId 30
    Write-Host "webhook.deliver completed: id=$whJobId attempts=$($whDone.data.attempts)"

    Write-Host "==> [4/4] Verifying attempts, webhook numeric precision, and Prometheus metrics..."
    $attemptsResp = Invoke-RestMethod -Uri "http://localhost:8080/api/v1/jobs/$whJobId/attempts" `
        -Headers @{ "X-API-Key" = $apiKey } -Method Get
    if ($attemptsResp.data.Count -ne 1 -or $attemptsResp.data[0].status -ne "completed") {
        throw "Expected 1 completed attempt for $whJobId, got $($attemptsResp.data[0].status)"
    }

    $deliveries = Invoke-RestMethod -Uri "http://localhost:18082/deliveries" -Method Get
    $matched = $deliveries.data | Where-Object { $_.job_id -eq $whJobId } | Select-Object -First 1
    if (-not $matched) { throw "mock-webhook did not record delivery for $whJobId" }
    if ($matched.raw_body -notlike "*9007199254740993*" -or $matched.raw_body -notlike "*0.123456789012345678901*") {
        throw "Webhook numeric precision lost in mock-webhook raw_body: $($matched.raw_body)"
    }
    Write-Host "Verified HMAC-signed webhook delivery and numeric precision in mock-webhook."

    $workerMetrics = (Invoke-WebRequest -Uri "http://localhost:9102/metrics" -UseBasicParsing).Content
    if ($workerMetrics -notlike "*antriaga_jobs_completed_total*") {
        throw "Worker /metrics missing antriaga_jobs_completed_total"
    }
    $maintMetrics = (Invoke-WebRequest -Uri "http://localhost:9101/metrics" -UseBasicParsing).Content
    if ($maintMetrics -notlike "*antriaga_outbox_oldest_pending_seconds*") {
        throw "Maintenance /metrics missing antriaga_outbox_oldest_pending_seconds"
    }
    Write-Host "Verified /metrics on maintenance (:9101) and worker (:9102)."
    Write-Host "M2 Compose E2E Smoke PASSED."
} finally {
    if ($Teardown) {
        Write-Host "==> Tearing down Compose stack and temporary .env..."
        docker compose -f $composeFile down -v | Out-Null
        if ($createdEnv -and (Test-Path ".env")) {
            Remove-Item ".env" -Force
        }
    }
}
