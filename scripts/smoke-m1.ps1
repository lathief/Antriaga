param(
    [switch]$Teardown
)

$ErrorActionPreference = "Stop"
$composeFile = "deployments/docker-compose.yml"
$createdEnv = $false

try {
    if (-not (Test-Path ".env")) {
        Write-Host "==> Generating temporary local .env from .env.example (random 32B pepper)..."
        $bytes = New-Object byte[] 32
        [System.Security.Cryptography.RandomNumberGenerator]::Create().GetBytes($bytes)
        $pepper = [Convert]::ToBase64String($bytes)
        $content = Get-Content -Raw ".env.example"
        $content = $content -replace "(?m)^AUTH_KEY_PEPPER_B64=.*$", "AUTH_KEY_PEPPER_B64=$pepper"
        Set-Content -Path ".env" -Value $content -Encoding UTF8 -NoNewline
        $createdEnv = $true
    }

    Write-Host "==> [1/3] Starting Docker Compose stack (mysql -> migrate -> api)..."
    docker compose -f $composeFile up -d --build
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

    Write-Host "==> Waiting for API /health/ready..."
    $ready = $false
    for ($i = 0; $i -lt 30; $i++) {
        try {
            $r = Invoke-RestMethod -Uri "http://localhost:8080/health/ready" -TimeoutSec 2
            if ($r.dependencies.mysql -eq "ok") {
                $ready = $true
                Write-Host "API ready: status=$($r.status) mysql=$($r.dependencies.mysql) redis=$($r.dependencies.redis)"
                break
            }
        } catch {}
        Start-Sleep -Seconds 1
    }
    if (-not $ready) {
        docker compose -f $composeFile logs --tail=50
        throw "API /health/ready did not become ready in time"
    }

    Write-Host "==> [2/3] Seeding local demo client and API key..."
    $seedOut = docker compose -f $composeFile run --rm --no-deps api /app/admin seed
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
    $apiKeyLine = ($seedOut | Where-Object { $_ -like "ANTRIAGA_API_KEY=*" } | Select-Object -First 1)
    if (-not $apiKeyLine) { throw "Failed to parse ANTRIAGA_API_KEY from seed output" }
    $apiKey = $apiKeyLine.Substring("ANTRIAGA_API_KEY=".Length).Trim()

    Write-Host "==> [3/3] Submitting email.send job and reading back status..."
    $body = '{"type":"email.send","payload_version":1,"payload":{"to":"smoke@example.com","subject":"M1 Smoke","template":"welcome"}}'
    $postResp = Invoke-WebRequest -Uri "http://localhost:8080/api/v1/jobs" -Method Post `
        -Headers @{ "X-API-Key" = $apiKey; "Idempotency-Key" = "m1-smoke-1" } `
        -ContentType "application/json" -Body $body -UseBasicParsing
    if ($postResp.StatusCode -ne 202) { throw "Expected 202, got $($postResp.StatusCode)" }
    $created = $postResp.Content | ConvertFrom-Json
    $jobId = $created.data.id
    $location = $postResp.Headers["Location"]
    Write-Host "POST /api/v1/jobs -> 202 Accepted | id=$jobId | Location=$location"

    $getResp = Invoke-RestMethod -Uri "http://localhost:8080/api/v1/jobs/$jobId" `
        -Headers @{ "X-API-Key" = $apiKey } -Method Get
    if ($getResp.data.status -ne "queued") { throw "Expected status queued, got $($getResp.data.status)" }
    Write-Host "GET /api/v1/jobs/$jobId -> 200 OK | status=$($getResp.data.status)"

    $swagResp = Invoke-WebRequest -Uri "http://localhost:8080/swagger/doc.json" -UseBasicParsing
    if ($swagResp.StatusCode -ne 200) { throw "Expected Swagger 200, got $($swagResp.StatusCode)" }
    Write-Host "GET /swagger/doc.json -> 200 OK"

    Write-Host "M1 Compose E2E Smoke PASSED."
} finally {
    if ($Teardown) {
        Write-Host "==> Tearing down Compose stack and temporary .env..."
        docker compose -f $composeFile down -v | Out-Null
        if ($createdEnv -and (Test-Path ".env")) {
            Remove-Item ".env" -Force
        }
    }
}
