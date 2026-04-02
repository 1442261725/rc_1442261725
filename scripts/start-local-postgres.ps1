$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$pgBin = 'D:\worktools\pgsql\bin'
$dataDir = Join-Path $root '.dev\postgres\data'
$logFile = Join-Path $root '.dev\postgres\log\postgres.log'

& "$pgBin\pg_isready.exe" -h localhost -p 55432 -U postgres | Out-Null
if ($LASTEXITCODE -ne 0) {
  & "$pgBin\pg_ctl.exe" -D $dataDir -l $logFile -o ' -p 55432 ' start | Out-Null
  Start-Sleep -Seconds 2
}

Write-Host 'PostgreSQL local dev instance is ready on localhost:55432'
