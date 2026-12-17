param(
    [switch]$Teardown
)

$ErrorActionPreference = "Stop"
$RepoRoot = Resolve-Path (Join-Path $PSScriptRoot "..")
$ComposeFile = Join-Path $RepoRoot "deployments\docker-compose.yml"
$EnvFile = Join-Path $RepoRoot ".env"
$DumpFile = Join-Path $env:TEMP "antriaga_backup_test.sql"

try {
    Write-Host "==> Ensuring MySQL is running..." -ForegroundColor Cyan
    & docker compose -f $ComposeFile --env-file $EnvFile up -d mysql migrate | Out-Null
    if ($LASTEXITCODE -ne 0) { throw "Failed to start mysql/migrate" }

    $tables = @("clients", "api_keys", "jobs", "job_attempts", "outbox_events")
    $before = @{}
    foreach ($t in $tables) {
        $cnt = (& docker compose -f $ComposeFile --env-file $EnvFile exec -T mysql mysql -uantriaga -plocal-password antriaga -N -e "SELECT COUNT(*) FROM $t").Trim()
        $before[$t] = [int]$cnt
    }

    Write-Host "==> Running mysqldump..." -ForegroundColor Cyan
    $dumpSw = [System.Diagnostics.Stopwatch]::StartNew()
    & docker compose -f $ComposeFile --env-file $EnvFile exec -T mysql mysqldump -uroot -plocal-root-password --single-transaction --routines --triggers antriaga > $DumpFile
    if ($LASTEXITCODE -ne 0) { throw "mysqldump failed" }
    $dumpSw.Stop()

    Write-Host "==> Creating clean target DB antriaga_restore_test and restoring..." -ForegroundColor Cyan
    & docker compose -f $ComposeFile --env-file $EnvFile exec -T mysql mysql -uroot -plocal-root-password -e "DROP DATABASE IF EXISTS antriaga_restore_test; CREATE DATABASE antriaga_restore_test;"
    if ($LASTEXITCODE -ne 0) { throw "Failed creating restore DB" }

    $restoreSw = [System.Diagnostics.Stopwatch]::StartNew()
    Get-Content $DumpFile -Raw | & docker compose -f $ComposeFile --env-file $EnvFile exec -T mysql mysql -uroot -plocal-root-password antriaga_restore_test
    if ($LASTEXITCODE -ne 0) { throw "Restore failed" }
    $restoreSw.Stop()

    Write-Host "==> Comparing row counts before vs after restore:" -ForegroundColor Green
    $mismatch = $false
    foreach ($t in $tables) {
        $afterCnt = [int]((& docker compose -f $ComposeFile --env-file $EnvFile exec -T mysql mysql -uroot -plocal-root-password antriaga_restore_test -N -e "SELECT COUNT(*) FROM $t").Trim())
        Write-Host ("  {0,-15} before={1,-6} after={2,-6}" -f $t, $before[$t], $afterCnt)
        if ($before[$t] -ne $afterCnt) { $mismatch = $true }
    }

    & docker compose -f $ComposeFile --env-file $EnvFile exec -T mysql mysql -uroot -plocal-root-password -e "DROP DATABASE IF EXISTS antriaga_restore_test;" | Out-Null

    if ($mismatch) { throw "Row count mismatch after restore!" }
    Write-Host ("==> Backup/Restore PASSED (dump={0:N2}s, restore/RTO={1:N2}s)" -f $dumpSw.Elapsed.TotalSeconds, $restoreSw.Elapsed.TotalSeconds) -ForegroundColor Green
}
finally {
    if (Test-Path $DumpFile) { Remove-Item $DumpFile -Force }
    if ($Teardown) {
        & docker compose -f $ComposeFile --env-file $EnvFile down -v --remove-orphans | Out-Null
    }
}
