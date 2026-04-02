# Reliable HTTP Notification Service Implementation Reference

## 1. Purpose

This document is an implementation reference for AI-assisted development of the reliable outbound HTTP notification service.

This document is not intended to explain the design to readers. It defines implementation constraints, domain contracts, module boundaries, and default behaviors that generated code should follow.

## 2. In Scope

The system is responsible for:

- Receiving outbound notification tasks from internal business systems
- Persisting tasks before delivery
- Delivering notifications to external HTTP/HTTPS endpoints asynchronously
- Applying vendor-specific protocol adaptation
- Retrying transient failures with delayed retry scheduling
- Recording attempt history and final task state
- Supporting dead-letter handling and manual replay
- Providing basic observability and operational safety controls

## 3. Out of Scope

The system does not own:

- Business decision logic for whether a notification should be created
- Cross-domain data aggregation across business systems
- Distributed transactions across internal and external systems
- Exactly-once delivery to third-party systems
- Generic workflow orchestration
- Generic iPaaS / ESB capabilities

## 4. Core Delivery Semantics

The system uses:

- At-least-once delivery semantics

Implications:

- Duplicate delivery is possible under retry and ambiguous timeout scenarios
- Internal and external idempotency must be considered in all implementations
- The system optimizes for reliable delivery rather than single-attempt uniqueness

## 5. Core Modules

All implementations should preserve the following module boundaries.

### 5.1 Intake Module

Responsibilities:

- Validate the incoming request shape
- Validate required fields
- Enforce request-level idempotency
- Create and persist a notification task
- Enqueue the task for asynchronous delivery
- Return acceptance status to the caller

Non-responsibilities:

- Direct synchronous delivery to the external vendor
- Vendor-specific protocol conversion
- Retry execution

### 5.2 Persistence Module

Responsibilities:

- Persist notification tasks
- Persist delivery attempt logs
- Serve as the source of truth for task state
- Support idempotent updates and state transitions

Non-responsibilities:

- Building vendor HTTP requests
- Applying retry policy logic outside persisted state transitions

### 5.3 Adapter Module

Responsibilities:

- Resolve vendor-specific target URL
- Build request headers
- Build request body
- Apply signing/authentication rules
- Parse vendor response
- Determine delivery result category
- Determine whether the failure is retryable when response semantics are vendor-specific

Non-responsibilities:

- Sending the HTTP request
- Updating database state directly
- Scheduling retries directly

### 5.4 Delivery Module

Responsibilities:

- Consume ready-to-send tasks from the main delivery channel
- Call the adapter to build request data
- Execute the HTTP request
- Convert raw transport outcomes into delivery results
- Trigger state transition handling

Non-responsibilities:

- Owning task persistence schema
- Owning business idempotency creation

### 5.5 Retry Module

Responsibilities:

- Classify retryable vs non-retryable outcomes
- Compute next retry time
- Increment retry counters
- Requeue retryable tasks into the delayed retry channel
- Route terminal failures into dead-letter handling

### 5.6 Operations Module

Responsibilities:

- Query task status
- Query attempt history
- Trigger manual replay for dead or failed tasks after correction
- Surface metrics, alerts, and backlog visibility

## 6. Domain Models

Implementations should keep these core domain model names or equivalent one-to-one mappings.

### 6.1 NotificationTask

Required fields:

- `id`
- `bizKey`
- `vendorCode`
- `eventType`
- `requestMethod`
- `targetUrl`
- `requestHeaders`
- `requestBody`
- `status`
- `retryCount`
- `maxRetryCount`
- `nextRetryAt`
- `lastErrorCode`
- `lastErrorMessage`
- `responseCode`
- `responseBodySummary`
- `createdAt`
- `updatedAt`

Notes:

- `bizKey` is the business idempotency key provided by upstream
- `targetUrl`, `requestHeaders`, and `requestBody` may be stored as final rendered values or normalized values depending on implementation stage
- The database record is the authoritative task state

### 6.2 NotificationAttemptLog

Required fields:

- `id`
- `taskId`
- `attemptNo`
- `vendorCode`
- `requestSnapshot`
- `responseCode`
- `responseBodySummary`
- `errorType`
- `errorMessage`
- `startedAt`
- `finishedAt`

### 6.3 VendorRequest

Required fields:

- `method`
- `url`
- `headers`
- `body`
- `timeoutConfig`

### 6.4 DeliveryDecision

Required fields:

- `resultType`
- `isSuccess`
- `isRetryable`
- `httpStatus`
- `errorCode`
- `errorMessage`
- `responseSummary`

`resultType` should map to one of:

- `SUCCESS`
- `RETRYABLE_FAILURE`
- `NON_RETRYABLE_FAILURE`

## 7. Request Contract

The intake request contract should include at least:

- `vendorCode`
- `eventType`
- `bizKey`
- `payload`

Recommended optional fields:

- `traceId`
- `sourceSystem`
- `priority`
- `metadata`

Contract rules:

- `vendorCode` is mandatory
- `eventType` is mandatory
- `bizKey` is mandatory
- `payload` is mandatory
- The intake layer should reject structurally invalid requests
- The intake layer should not call the external vendor synchronously

## 8. Idempotency Contract

### 8.1 Intake Idempotency

The system must prevent duplicate task creation for the same business event.

Default uniqueness contract:

- `bizKey + vendorCode + eventType`

Behavior on duplicate intake:

- Do not create a second active task for the same uniqueness contract
- Return the existing accepted task identity or a conflict-safe accepted response depending on API style

### 8.2 Processing Idempotency

The system must tolerate:

- Duplicate queue delivery
- Duplicate consumer execution
- Retry after ambiguous transport outcomes

Default protection mechanisms:

- Conditional state updates
- Unique task constraint
- State-machine based handling

### 8.3 Downstream Idempotency

If a vendor supports idempotency keys, implementations should propagate `bizKey` or a derived stable key.

## 9. State Machine Contract

The following task states are required:

- `ACCEPTED`
- `QUEUED`
- `PROCESSING`
- `RETRY_WAIT`
- `SUCCESS`
- `FAILED`
- `DEAD`

Allowed transitions:

- `ACCEPTED -> QUEUED`
- `QUEUED -> PROCESSING`
- `PROCESSING -> SUCCESS`
- `PROCESSING -> RETRY_WAIT`
- `RETRY_WAIT -> QUEUED`
- `PROCESSING -> FAILED`
- `PROCESSING -> DEAD`
- `FAILED -> QUEUED` for manual replay only
- `DEAD -> QUEUED` for manual replay only

Disallowed behaviors:

- Direct transition from `ACCEPTED` to `SUCCESS`
- Direct transition from `SUCCESS` to any non-terminal state
- Parallel processing of the same task in multiple workers without state guard

Implementation rule:

- State transitions must be persisted atomically enough to prevent duplicate active processing under normal concurrent conditions

## 10. Persistence Contract

### 10.1 Source of Truth

The database is the source of truth for:

- Current task status
- Retry counters
- Next retry schedule
- Final failure or success outcome

### 10.2 Required Tables

Minimum required tables:

- `notification_task`
- `notification_attempt_log`

### 10.3 Required Constraints

Minimum required constraints:

- Primary key on task ID
- Unique key on `biz_key + vendor_code + event_type`
- Indexes supporting status-based retrieval and replay operations

### 10.4 Required Update Semantics

Task updates should support:

- State-guarded updates
- Retry counter increments
- Last error overwrite
- Response summary storage
- Timestamp updates

## 11. Adapter Contract

The implementation must isolate vendor-specific logic behind a stable adapter interface.

Recommended interface shape:

```go
type VendorAdapter interface {
    BuildRequest(task NotificationTask) (VendorRequest, error)
    ParseResponse(resp HttpResponse) DeliveryDecision
    ParseTransportError(err error) DeliveryDecision
}
```

Adapter requirements:

- No direct database access
- No direct queue operations
- No direct retry scheduling
- No hidden side effects outside request building and response interpretation

Adapter responsibilities must include:

- URL resolution
- Header generation
- Body generation
- Authentication and signing
- Response parsing
- Vendor-specific success criteria
- Vendor-specific retryability rules if required

## 12. Delivery Execution Contract

The delivery worker path should follow this order:

1. Load or receive the target task identity
2. Confirm the task is eligible for delivery
3. Transition task state to `PROCESSING`
4. Resolve the adapter using `vendorCode`
5. Build `VendorRequest`
6. Execute HTTP request with configured timeout
7. Build `DeliveryDecision`
8. Persist attempt log
9. Apply success, retry, or terminal-failure state transition
10. Enqueue retry if required

Required behavior:

- The worker must never skip attempt logging on failure paths unless the process crashes before persistence
- HTTP timeout must be explicitly configured
- Transport errors must be classified and persisted

## 13. Retry Contract

### 13.1 Retryable Outcomes

Default retryable cases:

- Connect timeout
- Read timeout
- Temporary DNS/network error
- Connection refused
- HTTP `429`
- HTTP `5xx`
- Vendor-defined temporary failure

### 13.2 Non-Retryable Outcomes

Default non-retryable cases:

- Request parameter error
- Signature or authentication error
- Invalid configuration
- Deterministic `4xx` failure unless vendor-specific rules override it
- Request transformation error caused by invalid business payload

### 13.3 Backoff Defaults

Default delayed retry schedule:

- Retry 1: 1 minute
- Retry 2: 5 minutes
- Retry 3: 15 minutes
- Retry 4: 1 hour
- Retry 5: 6 hours
- Retry 6: 24 hours

Default terminal handling:

- Exceeding max retry count moves the task to `DEAD`

### 13.4 Retry Channel Contract

The system should separate:

- Main delivery traffic
- Delayed retry traffic
- Dead-letter traffic

Default delayed retry channel names may map to:

- `retry_1m`
- `retry_5m`
- `retry_15m`
- `retry_1h`
- `retry_6h`
- `retry_24h`

## 14. Queue and Async Contract

The system must deliver asynchronously.

Minimum queue roles:

- Main delivery queue for first-time send attempts
- Delayed retry queue or dedicated retry channel for retry attempts
- Dead-letter handling path for terminal failures

Implementation constraints:

- Intake should persist before enqueue when possible
- Delivery workers should process only queued and eligible tasks
- Retry requeue should not bypass persistent retry state updates

## 15. Consistency Contract

Known consistency gap scenarios include:

- Database write succeeds but queue publish fails
- Queue publish succeeds but process fails before follow-up update
- Consumer processes the same message more than once

Minimum implementation rules:

- Persist task before enqueue when creating new tasks
- Treat the database state as authoritative
- Make consumer execution idempotent
- Prefer outbox-style evolution if stronger consistency becomes necessary

## 16. Operational Constraints

The implementation must support the following operational controls.

### 16.1 Timeouts

- Outbound HTTP requests must use explicit connect and read timeouts
- Timeouts should be configurable by vendor or globally with vendor override support

### 16.2 Concurrency Limits

- Delivery concurrency must be bounded
- Vendor-specific concurrency or rate limits should be supported

### 16.3 Failure Isolation

Later evolution should allow per-vendor isolation for:

- Worker pool
- Queue partitioning
- Rate limiting
- Circuit breaking

### 16.4 Logging

The implementation must emit structured logs for:

- Intake acceptance
- Delivery start
- Delivery result
- Retry scheduling
- Terminal failure
- Manual replay

Sensitive values must not be logged in raw form if they contain secrets or personal data.

## 17. Observability Contract

Minimum metrics categories:

- Intake request count
- Accepted task count
- Delivery success count
- Delivery failure count
- Retry count
- Dead-letter count
- Queue backlog
- Vendor-specific success/failure rates
- Delivery latency

Minimum query capabilities:

- Query task by task ID
- Query task by `bizKey`
- Query attempts by task ID
- Query failed and dead tasks by vendor and time range

## 18. Manual Replay Contract

Manual replay is allowed only for:

- `FAILED`
- `DEAD`

Replay requirements:

- Replay action must be auditable
- Replay should re-enter the normal queue-based flow
- Replay should preserve task identity unless a new task strategy is explicitly adopted
- Replay should not bypass state validation

## 19. Evolution Constraints

The following evolution path is expected:

- Stage 1: Intake + persistence + worker
- Stage 2: Main queue introduction
- Stage 3: Delayed retry queue introduction
- Stage 4: Vendor isolation
- Stage 5: Config centralization and adapter platformization
- Stage 6: Operations and governance enhancement

Generated code should not prematurely introduce:

- Workflow engines
- Generic DSL transformation systems
- Exactly-once claims
- Heavy platform governance features before core delivery stability exists

## 20. Scale Guidance

This design is intended for medium-scale outbound notification workloads.

Reasonable default target range:

- Intake QPS: several hundred up to around 2000
- Delivery throughput: several hundred to several thousand notifications per second
- Daily volume: millions to low tens of millions

These values are not guarantees. Capacity depends on:

- External HTTP latency
- Retry ratio
- Supplier limits
- Worker concurrency
- Queue behavior
- Operational maturity

## 21. Default Technology Direction

Technology choice is not fixed by this document, but the implementation should align with the following principles:

- Relational database as task state source of truth
- Queue-based async delivery for scaled versions
- Delayed retry channel support
- Structured logging and metrics support
- Explicit timeout and concurrency control

If implementation is in Go, generated code should prefer:

- Clear module boundaries
- Explicit interfaces
- Controlled goroutine lifecycle
- Context-aware request handling
- Bounded worker pools

## 22. What Generated Code Must Not Do

Generated code must not:

- Send notifications synchronously in the intake path as the default behavior
- Merge vendor-specific logic directly into the generic delivery loop
- Skip persistence before claiming acceptance
- Treat HTTP 200 as universally successful without vendor parsing rules
- Retry deterministic non-retryable failures indefinitely
- Assume exactly-once delivery
- Bypass the task state machine for replay or retry
- Store operational truth only in memory

## 23. Database DDL Reference

The following DDL is a default relational schema reference. It is intentionally conservative and can be adapted to PostgreSQL or MySQL naming conventions.

### 23.1 `notification_task`

```sql
CREATE TABLE notification_task (
    id                  BIGSERIAL PRIMARY KEY,
    task_uuid           VARCHAR(64)  NOT NULL,
    biz_key             VARCHAR(128) NOT NULL,
    vendor_code         VARCHAR(64)  NOT NULL,
    event_type          VARCHAR(64)  NOT NULL,
    source_system       VARCHAR(64)  NULL,
    trace_id            VARCHAR(128) NULL,
    request_method      VARCHAR(16)  NOT NULL DEFAULT 'POST',
    target_url          TEXT         NOT NULL,
    request_headers     JSONB        NOT NULL,
    request_body        JSONB        NOT NULL,
    status              VARCHAR(32)  NOT NULL,
    priority            INTEGER      NOT NULL DEFAULT 0,
    retry_count         INTEGER      NOT NULL DEFAULT 0,
    max_retry_count     INTEGER      NOT NULL DEFAULT 6,
    next_retry_at       TIMESTAMPTZ  NULL,
    last_error_code     VARCHAR(64)  NULL,
    last_error_message  TEXT         NULL,
    response_code       INTEGER      NULL,
    response_body_summary TEXT       NULL,
    accepted_at         TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    queued_at           TIMESTAMPTZ  NULL,
    processing_at       TIMESTAMPTZ  NULL,
    success_at          TIMESTAMPTZ  NULL,
    failed_at           TIMESTAMPTZ  NULL,
    dead_at             TIMESTAMPTZ  NULL,
    created_at          TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    version             BIGINT       NOT NULL DEFAULT 0,
    CONSTRAINT uk_notification_task_biz UNIQUE (biz_key, vendor_code, event_type),
    CONSTRAINT uk_notification_task_uuid UNIQUE (task_uuid)
);

CREATE INDEX idx_notification_task_status_retry
    ON notification_task (status, next_retry_at);

CREATE INDEX idx_notification_task_vendor_status
    ON notification_task (vendor_code, status);

CREATE INDEX idx_notification_task_biz_key
    ON notification_task (biz_key);

CREATE INDEX idx_notification_task_created_at
    ON notification_task (created_at);
```

Implementation notes:

- `task_uuid` is the externally visible task identity; `id` can remain an internal surrogate key
- `version` may be used for optimistic locking
- `request_headers` and `request_body` may be changed to `TEXT` if JSON types are unavailable

### 23.2 `notification_attempt_log`

```sql
CREATE TABLE notification_attempt_log (
    id                    BIGSERIAL PRIMARY KEY,
    task_id               BIGINT       NOT NULL,
    attempt_no            INTEGER      NOT NULL,
    vendor_code           VARCHAR(64)  NOT NULL,
    request_method        VARCHAR(16)  NOT NULL,
    request_url           TEXT         NOT NULL,
    request_headers       JSONB        NULL,
    request_body_summary  TEXT         NULL,
    response_code         INTEGER      NULL,
    response_body_summary TEXT         NULL,
    result_type           VARCHAR(32)  NOT NULL,
    error_type            VARCHAR(64)  NULL,
    error_code            VARCHAR(64)  NULL,
    error_message         TEXT         NULL,
    started_at            TIMESTAMPTZ  NOT NULL,
    finished_at           TIMESTAMPTZ  NOT NULL,
    duration_ms           BIGINT       NOT NULL,
    created_at            TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    CONSTRAINT fk_attempt_task
        FOREIGN KEY (task_id) REFERENCES notification_task(id)
);

CREATE INDEX idx_attempt_task_id
    ON notification_attempt_log (task_id, attempt_no);

CREATE INDEX idx_attempt_vendor_created_at
    ON notification_attempt_log (vendor_code, created_at);
```

### 23.3 Optional `notification_replay_log`

```sql
CREATE TABLE notification_replay_log (
    id               BIGSERIAL PRIMARY KEY,
    task_id          BIGINT       NOT NULL,
    operator_id      VARCHAR(64)  NOT NULL,
    operator_source  VARCHAR(64)  NOT NULL,
    replay_reason    TEXT         NOT NULL,
    created_at       TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    CONSTRAINT fk_replay_task
        FOREIGN KEY (task_id) REFERENCES notification_task(id)
);
```

This table is optional but recommended if manual replay is part of the first implementation.

## 24. API Schema Reference

The following API contracts are defaults for the intake and operations APIs.

### 24.1 Create Notification Task

Endpoint:

- `POST /api/v1/notifications`

Request body:

```json
{
  "vendorCode": "crm_supplier_a",
  "eventType": "subscription_paid",
  "bizKey": "subscription_10001_paid",
  "sourceSystem": "billing-service",
  "traceId": "trace-20260401-0001",
  "priority": 0,
  "payload": {
    "userId": 123,
    "contactId": "C888",
    "status": "paid"
  },
  "metadata": {
    "operator": "system"
  }
}
```

Success response:

```json
{
  "code": "ACCEPTED",
  "message": "notification accepted",
  "data": {
    "taskId": "ntf_01J0000000000000000000000",
    "bizKey": "subscription_10001_paid",
    "status": "ACCEPTED"
  }
}
```

Validation rules:

- `vendorCode` required, max length 64
- `eventType` required, max length 64
- `bizKey` required, max length 128
- `sourceSystem` optional, max length 64
- `traceId` optional, max length 128
- `priority` optional, integer, default `0`
- `payload` required, object
- `metadata` optional, object

Duplicate accepted response example:

```json
{
  "code": "ALREADY_ACCEPTED",
  "message": "notification already accepted",
  "data": {
    "taskId": "ntf_01J0000000000000000000000",
    "bizKey": "subscription_10001_paid",
    "status": "ACCEPTED"
  }
}
```

### 24.2 Query Notification Task

Endpoint:

- `GET /api/v1/notifications/{taskId}`

Success response:

```json
{
  "code": "OK",
  "message": "success",
  "data": {
    "taskId": "ntf_01J0000000000000000000000",
    "bizKey": "subscription_10001_paid",
    "vendorCode": "crm_supplier_a",
    "eventType": "subscription_paid",
    "status": "RETRY_WAIT",
    "retryCount": 2,
    "maxRetryCount": 6,
    "nextRetryAt": "2026-04-01T18:30:00Z",
    "lastErrorCode": "HTTP_503",
    "lastErrorMessage": "upstream service unavailable",
    "createdAt": "2026-04-01T18:00:00Z",
    "updatedAt": "2026-04-01T18:05:00Z"
  }
}
```

### 24.3 Query by Business Key

Endpoint:

- `GET /api/v1/notifications:by-biz-key?vendorCode={vendorCode}&eventType={eventType}&bizKey={bizKey}`

This endpoint is optional but recommended for operational lookup and duplicate intake handling.

### 24.4 Query Attempt Logs

Endpoint:

- `GET /api/v1/notifications/{taskId}/attempts`

Success response:

```json
{
  "code": "OK",
  "message": "success",
  "data": [
    {
      "attemptNo": 1,
      "resultType": "RETRYABLE_FAILURE",
      "responseCode": 503,
      "errorCode": "HTTP_503",
      "errorMessage": "service unavailable",
      "startedAt": "2026-04-01T18:00:05Z",
      "finishedAt": "2026-04-01T18:00:06Z",
      "durationMs": 980
    }
  ]
}
```

### 24.5 Manual Replay

Endpoint:

- `POST /api/v1/notifications/{taskId}/replay`

Request body:

```json
{
  "operatorId": "ops_user_001",
  "operatorSource": "admin-console",
  "reason": "vendor credentials rotated and fixed"
}
```

Success response:

```json
{
  "code": "REPLAY_ACCEPTED",
  "message": "replay accepted",
  "data": {
    "taskId": "ntf_01J0000000000000000000000",
    "status": "QUEUED"
  }
}
```

Replay rules:

- Only `FAILED` and `DEAD` tasks may be replayed
- Replay must be auditable
- Replay must re-enter the normal queue-based flow

### 24.6 API Response Envelope

Default response envelope:

```json
{
  "code": "OK",
  "message": "success",
  "data": {}
}
```

Response envelope rules:

- `code` is stable and machine-readable
- `message` is human-readable
- `data` may be object, array, or `null`

## 25. Error Code Reference

Error codes should be stable and implementation-independent. They should be used in API responses, logs, and internal classification where applicable.

### 25.1 Intake Errors

- `INVALID_REQUEST`: request body is structurally invalid
- `MISSING_VENDOR_CODE`: `vendorCode` missing
- `MISSING_EVENT_TYPE`: `eventType` missing
- `MISSING_BIZ_KEY`: `bizKey` missing
- `MISSING_PAYLOAD`: `payload` missing
- `UNSUPPORTED_VENDOR`: unknown vendor code
- `DUPLICATE_TASK`: duplicate task already exists
- `UNAUTHORIZED_CALLER`: caller authentication failed
- `FORBIDDEN_CALLER`: caller is authenticated but not allowed

### 25.2 Delivery and Adapter Errors

- `ADAPTER_NOT_FOUND`: no adapter registered for `vendorCode`
- `REQUEST_BUILD_FAILED`: adapter failed to render request
- `SIGNATURE_BUILD_FAILED`: signing or auth material generation failed
- `INVALID_VENDOR_CONFIG`: vendor config is missing or invalid
- `HTTP_CONNECT_TIMEOUT`: connect timeout
- `HTTP_READ_TIMEOUT`: read timeout
- `HTTP_CONNECTION_ERROR`: connection failed
- `HTTP_429`: vendor returned 429
- `HTTP_5XX`: vendor returned 5xx
- `HTTP_4XX_NON_RETRYABLE`: deterministic non-retryable 4xx
- `RESPONSE_PARSE_FAILED`: response could not be parsed
- `VENDOR_TEMPORARY_FAILURE`: vendor-specific temporary failure
- `VENDOR_PERMANENT_FAILURE`: vendor-specific permanent failure

### 25.3 Persistence and Queue Errors

- `TASK_NOT_FOUND`: task not found
- `TASK_STATE_CONFLICT`: task is not in an allowed state for the requested operation
- `PERSISTENCE_WRITE_FAILED`: database write failed
- `QUEUE_PUBLISH_FAILED`: queue publish failed
- `RETRY_SCHEDULE_FAILED`: retry scheduling failed
- `REPLAY_NOT_ALLOWED`: replay requested for non-replayable state

### 25.4 Success and Operation Codes

- `OK`: generic successful query or operation
- `ACCEPTED`: task accepted
- `ALREADY_ACCEPTED`: duplicate intake but existing task accepted
- `REPLAY_ACCEPTED`: replay accepted

### 25.5 Error Mapping Guidance

Default API status mapping guidance:

- `OK`, `ACCEPTED`, `ALREADY_ACCEPTED`, `REPLAY_ACCEPTED` -> HTTP 200 or 202 depending on API style
- `INVALID_REQUEST`, `MISSING_*` -> HTTP 400
- `UNAUTHORIZED_CALLER` -> HTTP 401
- `FORBIDDEN_CALLER` -> HTTP 403
- `TASK_NOT_FOUND` -> HTTP 404
- `DUPLICATE_TASK` -> HTTP 200, 202, or 409 depending on duplicate strategy
- `TASK_STATE_CONFLICT`, `REPLAY_NOT_ALLOWED` -> HTTP 409
- `PERSISTENCE_WRITE_FAILED`, `QUEUE_PUBLISH_FAILED` -> HTTP 500

### 25.6 Logging Guidance for Error Codes

Structured logs should include at minimum:

- `taskId`
- `bizKey`
- `vendorCode`
- `eventType`
- `status`
- `errorCode`
- `errorMessage`
- `traceId`

For delivery attempt logs, also include:

- `attemptNo`
- `resultType`
- `responseCode`
- `durationMs`
