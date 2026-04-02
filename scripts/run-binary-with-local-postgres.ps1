$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$env:STORAGE_DRIVER = 'postgres'
$env:STORAGE_DSN = 'host=localhost port=55432 user=postgres dbname=rightcapital sslmode=disable'
$env:BROKER_MODE = 'memory'
& (Join-Path $PSScriptRoot 'start-local-postgres.ps1')
& (Join-Path $root '.dev\app\bin\notification-service.exe')
