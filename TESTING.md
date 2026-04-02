# Testing Flow

## Purpose

This document defines the module-based testing chain for the reliable HTTP notification service.
It is intended for developer execution and AI-assisted implementation verification.

## Test Levels

1. Module unit tests
2. Module integration tests
3. End-to-end local environment verification
4. Regression checklist after code changes

## Prerequisites

### Local dependencies

Start PostgreSQL:

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File scripts\start-local-postgres.ps1
```

Start RabbitMQ:

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File scripts\start-local-rabbitmq.ps1
```

### Local run modes

Memory mode:

```powershell
go test ./...
```

PostgreSQL + RabbitMQ mode:

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File scripts\run-with-local-postgres-rabbitmq.ps1
```

## Module Test Chain

### 1. Config module

Goal:
- Verify env parsing
- Verify broker/storage/outbound config loading
- Verify vendor concurrency parsing

Commands:

```powershell
go test ./internal/config -v
```

Focus:
- `BROKER_MODE`
- `STORAGE_DRIVER`
- `OUTBOUND_*`
- malformed config handling

### 2. Common and domain contracts

Goal:
- Verify error codes and response envelope remain stable
- Verify domain object compatibility after field changes

Commands:

```powershell
go test ./internal/common ./internal/domain -v
```

Focus:
- request/response contract stability
- task status values
- replay/attempt/domain shape compatibility

### 3. Adapter module

Goal:
- Verify supported vendor registry
- Verify default adapter request construction
- Verify response and transport error mapping

Commands:

```powershell
go test ./internal/adapter -v
```

Focus:
- supported vendors: `mock-success`, `mock-retry`, `mock-fail`, `mock`, `default`
- unsupported vendor rejected by intake instead of silently defaulting
- outbound timeout config is propagated into built requests

### 4. Delivery client module

Goal:
- Verify HTTP client behavior and timeout contract

Commands:

```powershell
go test ./internal/delivery -v
```

Focus:
- request execution
- mock transport behavior
- timeout path classification

### 5. Queue module

Goal:
- Verify memory queue semantics and MQ abstractions
- Verify receipt ack/nack semantics
- Verify retry bucket routing helpers

Commands:

```powershell
go test ./internal/queue -v
```

Focus:
- enqueue/dequeue behavior
- `DequeueWithReceipt`
- ack/nack behavior in memory implementation
- retry lane backlog visibility

### 6. Repository module

Goal:
- Verify persistence contract in memory and SQL implementations
- Verify task filtering for failed/dead queries
- Verify replay audit persistence

Commands:

```powershell
go test ./internal/repository/memory -v
go test ./internal/repository/sql -v
```

Focus:
- create/get/idempotent lookup
- state transitions
- attempt log append/list
- replay log append/list
- failed/dead filtering via `ListTasksByFilter`

Notes:
- SQL tests require local PostgreSQL.
- `TEST_POSTGRES_DSN` may be set explicitly when needed.

### 7. Intake service module

Goal:
- Verify acceptance path and strict validation
- Verify idempotent create behavior
- Verify unsupported vendor rejection

Commands:

```powershell
go test ./internal/service/intake -v
```

Focus:
- required fields
- length constraints
- duplicate request returns existing task
- accepted task enters `QUEUED`
- queue publish happens once

### 8. Ops service module

Goal:
- Verify attempts query, failed/dead query, replay audit query, replay behavior

Commands:

```powershell
go test ./internal/service/ops -v
```

Focus:
- `ListAttempts`
- `ListTerminalTasks`
- `ListReplayLogs`
- `Replay` only allowed for `FAILED` and `DEAD`
- replay audit persisted before enqueue

### 9. Worker module

Goal:
- Verify execution path, retry path, dead-letter path, vendor concurrency limit

Commands:

```powershell
go test ./internal/worker -v
```

Focus:
- executor success path
- executor retry path
- retry to dead-letter escalation
- vendor limiter behavior
- worker ack/nack behavior

### 10. HTTP handler and router module

Goal:
- Verify public HTTP routes, query validation, metrics exposure

Commands:

```powershell
go test ./internal/api/http ./internal/httpserver -v
```

Focus:
- create/query/attempts/replay/replays
- failed/dead list query routes
- invalid `limit/from/to` handling
- `/metrics` text output and core counters

### 11. Observability module

Goal:
- Verify runtime metrics rendering and queue backlog reporting

Commands:

```powershell
go test ./internal/observability/metrics -v
```

Focus:
- intake/accepted counters
- delivery success/failure counters
- retry/dead-letter counters
- latency metrics
- per-vendor counters
- queue backlog metrics

## Recommended Execution Order

### Fast local regression

Use after small code changes.

```powershell
go test ./internal/service/intake ./internal/service/ops ./internal/api/http ./internal/httpserver ./internal/worker -v
```

### Full module regression

Use after cross-module changes.

```powershell
go test ./... -v
```

### Storage-focused regression

Use after repository or migration changes.

```powershell
go test ./internal/repository/memory ./internal/repository/sql ./internal/service/intake ./internal/service/ops -v
```

### Queue and worker regression

Use after broker/worker/retry changes.

```powershell
go test ./internal/queue ./internal/worker ./internal/observability/metrics -v
```

## End-to-End Test Chain

### A. Start dependencies

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File scripts\start-local-postgres.ps1
powershell -NoProfile -ExecutionPolicy Bypass -File scripts\start-local-rabbitmq.ps1
```

### B. Start service

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File scripts\run-with-local-postgres-rabbitmq.ps1
```

### C. Health check

```powershell
curl.exe -s -S http://localhost:8080/healthz
```

Expected:
- HTTP 200
- body contains `status=up` or equivalent JSON envelope

### D. Create notification

```powershell
curl.exe -s -S -X POST http://localhost:8080/api/v1/notifications ^
  -H "Content-Type: application/json" ^
  -d "{\"vendorCode\":\"mock-success\",\"eventType\":\"subscription_paid\",\"bizKey\":\"biz-e2e-001\",\"payload\":{\"userId\":123}}"
```

Expected:
- HTTP 202
- code is `ACCEPTED` or `ALREADY_ACCEPTED`
- response contains `taskId`

### E. Query task status

```powershell
curl.exe -s -S http://localhost:8080/api/v1/notifications/<taskId>
```

Expected:
- task eventually reaches `SUCCESS` for `mock-success`

### F. Query attempts

```powershell
curl.exe -s -S http://localhost:8080/api/v1/notifications/<taskId>/attempts
```

Expected:
- at least one attempt log exists

### G. Trigger failed path

Create a failed notification:

```powershell
curl.exe -s -S -X POST http://localhost:8080/api/v1/notifications ^
  -H "Content-Type: application/json" ^
  -d "{\"vendorCode\":\"mock-fail\",\"eventType\":\"subscription_paid\",\"bizKey\":\"biz-e2e-fail-001\",\"payload\":{\"userId\":123}}"
```

Then query failed list:

```powershell
curl.exe -s -S "http://localhost:8080/api/v1/notifications/failed?limit=20"
```

Expected:
- failed task visible in list

### H. Replay failed task

```powershell
curl.exe -s -S -X POST http://localhost:8080/api/v1/notifications/<taskId>/replay ^
  -H "Content-Type: application/json" ^
  -d "{\"operatorId\":\"ops-1\",\"operatorSource\":\"console\",\"reason\":\"manual replay\"}"
```

Expected:
- HTTP 202
- task returns to `QUEUED`
- replay audit log persisted

### I. Query replay audit

```powershell
curl.exe -s -S http://localhost:8080/api/v1/notifications/<taskId>/replays
```

Expected:
- replay entry contains `operatorId`, `operatorSource`, `reason`

### J. Metrics check

```powershell
curl.exe -s -S http://localhost:8080/metrics
```

Expected:
- output includes:
  - `notification_intake_requests_total`
  - `notification_accepted_total`
  - `notification_delivery_success_total`
  - `notification_delivery_failure_total`
  - `notification_retry_total`
  - `notification_dead_letter_total`
  - `notification_queue_backlog`

## Regression Checklist By Change Type

### If changing intake validation
- run `./internal/service/intake`
- run `./internal/api/http`

### If changing repository or migration
- run `./internal/repository/memory`
- run `./internal/repository/sql`
- run `./internal/service/ops`

### If changing adapter or outbound behavior
- run `./internal/adapter`
- run `./internal/delivery`
- run `./internal/worker`

### If changing queue or retry logic
- run `./internal/queue`
- run `./internal/worker`
- run `./internal/httpserver`

### If changing metrics or ops routes
- run `./internal/observability/metrics`
- run `./internal/service/ops`
- run `./internal/api/http`
- run `./internal/httpserver`

## Minimum Acceptance Gate

A change is not considered complete unless all of the following pass:

1. `go test ./... -v`
2. `/healthz` returns 200
3. create notification path returns 202
4. success path reaches `SUCCESS`
5. failed path visible in failed/dead queries
6. replay persists audit log and requeues task
7. `/metrics` exposes core counters