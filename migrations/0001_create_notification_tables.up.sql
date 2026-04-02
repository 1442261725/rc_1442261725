CREATE TABLE notification_task (
    id                    BIGSERIAL PRIMARY KEY,
    task_uuid             VARCHAR(64)  NOT NULL,
    biz_key               VARCHAR(128) NOT NULL,
    vendor_code           VARCHAR(64)  NOT NULL,
    event_type            VARCHAR(64)  NOT NULL,
    source_system         VARCHAR(64)  NULL,
    trace_id              VARCHAR(128) NULL,
    request_method        VARCHAR(16)  NOT NULL DEFAULT 'POST',
    target_url            TEXT         NOT NULL,
    request_headers       JSONB        NOT NULL,
    request_body          JSONB        NOT NULL,
    status                VARCHAR(32)  NOT NULL,
    priority              INTEGER      NOT NULL DEFAULT 0,
    retry_count           INTEGER      NOT NULL DEFAULT 0,
    max_retry_count       INTEGER      NOT NULL DEFAULT 6,
    next_retry_at         TIMESTAMPTZ  NULL,
    last_error_code       VARCHAR(64)  NULL,
    last_error_message    TEXT         NULL,
    response_code         INTEGER      NULL,
    response_body_summary TEXT         NULL,
    accepted_at           TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    queued_at             TIMESTAMPTZ  NULL,
    processing_at         TIMESTAMPTZ  NULL,
    success_at            TIMESTAMPTZ  NULL,
    failed_at             TIMESTAMPTZ  NULL,
    dead_at               TIMESTAMPTZ  NULL,
    created_at            TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at            TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    version               BIGINT       NOT NULL DEFAULT 0,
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

CREATE TABLE notification_attempt_log (
    id                    BIGSERIAL PRIMARY KEY,
    task_id               BIGINT       NOT NULL,
    attempt_no            INTEGER      NOT NULL,
    vendor_code           VARCHAR(64)  NOT NULL,
    request_method        VARCHAR(16)  NOT NULL,
    request_url           TEXT         NOT NULL,
    request_headers       JSONB        NULL,
    request_body_summary   TEXT         NULL,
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
