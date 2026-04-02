$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$env:STORAGE_DRIVER = 'postgres'
$env:STORAGE_DSN = 'host=localhost port=55432 user=postgres dbname=rightcapital sslmode=disable'
$env:BROKER_MODE = 'memory'
$env:GO111MODULE = 'on'
$env:GOCACHE = Join-Path $root '.gocache'
$env:GOMODCACHE = Join-Path $root '.gomodcache'

& (Join-Path $PSScriptRoot 'start-local-postgres.ps1')

Set-Location $root
go run ./cmd/notification-service
