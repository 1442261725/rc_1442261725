package sqlrepo

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"rightcapital/internal/domain"
	"rightcapital/internal/repository"
)

const defaultMaxRetryCount = 6

var errStateConflict = errors.New("notification task state conflict")

type Repository struct {
	db *sql.DB
}

func New(db *sql.DB) *Repository { return &Repository{db: db} }

func (r *Repository) Create(ctx context.Context, input domain.CreateTaskInput) (*domain.NotificationTask, bool, error) {
	if r.db == nil {
		return nil, false, fmt.Errorf("database handle is nil")
	}
	now := input.AcceptedAt
	if now.IsZero() {
		now = time.Now().UTC()
	}
	requestHeaders, err := marshalJSON(input.RequestHeaders)
	if err != nil {
		return nil, false, err
	}
	requestBody, err := marshalJSON(input.RequestBody)
	if err != nil {
		return nil, false, err
	}
	query := `
INSERT INTO notification_task (
    task_uuid, biz_key, vendor_code, event_type,
    source_system, trace_id, request_method, target_url,
    request_headers, request_body, status, priority,
    retry_count, max_retry_count, accepted_at,
    queued_at, processing_at, success_at, failed_at, dead_at,
    created_at, updated_at, version
) VALUES (
    $1, $2, $3, $4,
    NULLIF($5, ''), NULLIF($6, ''), $7, $8,
    $9, $10, $11, $12,
    0, $13, $14,
    NULL, NULL, NULL, NULL, NULL,
    $14, $14, 1
)
ON CONFLICT (biz_key, vendor_code, event_type) DO NOTHING
RETURNING id, task_uuid, biz_key, vendor_code, event_type, source_system, trace_id, request_method, target_url,
          request_headers, request_body, status, priority, retry_count, max_retry_count, next_retry_at,
          last_error_code, last_error_message, response_code, response_body_summary, accepted_at,
          queued_at, processing_at, success_at, failed_at, dead_at, created_at, updated_at, version`
	row := r.db.QueryRowContext(ctx, query,
		input.TaskUUID, input.BizKey, input.VendorCode, input.EventType,
		strings.TrimSpace(input.SourceSystem), strings.TrimSpace(input.TraceID), nonEmpty(input.RequestMethod, "POST"), input.TargetURL,
		requestHeaders, requestBody, domain.NotificationTaskStatusAccepted, input.Priority, maxRetryCount(input.MaxRetryCount), now,
	)
	task, scanErr := scanTask(row)
	if scanErr == nil {
		return task, true, nil
	}
	if !errors.Is(scanErr, sql.ErrNoRows) {
		return nil, false, scanErr
	}
	existing, err := r.GetByBusinessKey(ctx, input.BizKey, input.VendorCode, input.EventType)
	if err != nil {
		return nil, false, err
	}
	return existing, false, nil
}

func (r *Repository) GetByTaskUUID(ctx context.Context, taskUUID string) (*domain.NotificationTask, error) {
	const query = `SELECT id, task_uuid, biz_key, vendor_code, event_type, source_system, trace_id, request_method, target_url,
       request_headers, request_body, status, priority, retry_count, max_retry_count, next_retry_at,
       last_error_code, last_error_message, response_code, response_body_summary, accepted_at,
       queued_at, processing_at, success_at, failed_at, dead_at, created_at, updated_at, version
FROM notification_task WHERE task_uuid = $1`
	row := r.db.QueryRowContext(ctx, query, taskUUID)
	task, err := scanTask(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, repository.ErrTaskNotFound
		}
		return nil, err
	}
	return task, nil
}

func (r *Repository) GetByBusinessKey(ctx context.Context, bizKey, vendorCode, eventType string) (*domain.NotificationTask, error) {
	const query = `SELECT id, task_uuid, biz_key, vendor_code, event_type, source_system, trace_id, request_method, target_url,
       request_headers, request_body, status, priority, retry_count, max_retry_count, next_retry_at,
       last_error_code, last_error_message, response_code, response_body_summary, accepted_at,
       queued_at, processing_at, success_at, failed_at, dead_at, created_at, updated_at, version
FROM notification_task WHERE biz_key = $1 AND vendor_code = $2 AND event_type = $3`
	row := r.db.QueryRowContext(ctx, query, bizKey, vendorCode, eventType)
	task, err := scanTask(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, repository.ErrTaskNotFound
		}
		return nil, err
	}
	return task, nil
}

func (r *Repository) ListTasksByFilter(ctx context.Context, filter domain.NotificationTaskQueryFilter) ([]domain.NotificationTask, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = 100
	}

	conditions := []string{"1=1"}
	args := make([]any, 0, 8)
	argPos := 1
	terminalExpr := "COALESCE(dead_at, failed_at, updated_at, created_at)"

	if vendor := strings.TrimSpace(filter.VendorCode); vendor != "" {
		conditions = append(conditions, fmt.Sprintf("vendor_code = $%d", argPos))
		args = append(args, vendor)
		argPos++
	}
	if len(filter.Statuses) > 0 {
		statusArgs := make([]string, 0, len(filter.Statuses))
		for _, status := range filter.Statuses {
			statusArgs = append(statusArgs, fmt.Sprintf("$%d", argPos))
			args = append(args, status)
			argPos++
		}
		conditions = append(conditions, "status IN ("+strings.Join(statusArgs, ", ")+")")
	}
	if filter.From != nil {
		conditions = append(conditions, fmt.Sprintf("%s >= $%d", terminalExpr, argPos))
		args = append(args, *filter.From)
		argPos++
	}
	if filter.To != nil {
		conditions = append(conditions, fmt.Sprintf("%s <= $%d", terminalExpr, argPos))
		args = append(args, *filter.To)
		argPos++
	}

	args = append(args, limit)
	querySQL := `SELECT id, task_uuid, biz_key, vendor_code, event_type, source_system, trace_id, request_method, target_url,
       request_headers, request_body, status, priority, retry_count, max_retry_count, next_retry_at,
       last_error_code, last_error_message, response_code, response_body_summary, accepted_at,
       queued_at, processing_at, success_at, failed_at, dead_at, created_at, updated_at, version
FROM notification_task WHERE ` + strings.Join(conditions, " AND ") + fmt.Sprintf(" ORDER BY %s DESC, id DESC LIMIT $%d", terminalExpr, argPos)

	rows, err := r.db.QueryContext(ctx, querySQL, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]domain.NotificationTask, 0)
	for rows.Next() {
		task, err := scanTaskFromRows(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, *task)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return items, nil
}
func (r *Repository) ListAttemptLogs(ctx context.Context, taskUUID string) ([]domain.NotificationAttemptLog, error) {
	const query = `SELECT l.id, l.task_id, l.attempt_no, l.vendor_code, l.request_method, l.request_url,
       l.request_headers, l.request_body_summary, l.response_code, l.response_body_summary, l.result_type,
       l.error_type, l.error_code, l.error_message, l.started_at, l.finished_at, l.duration_ms, l.created_at
FROM notification_attempt_log l
JOIN notification_task t ON t.id = l.task_id
WHERE t.task_uuid = $1
ORDER BY l.attempt_no ASC, l.id ASC`
	rows, err := r.db.QueryContext(ctx, query, taskUUID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanAttemptLogs(rows)
}

func (r *Repository) AppendReplayLog(ctx context.Context, taskUUID string, replay domain.NotificationReplayLog) error {
	task, err := r.GetByTaskUUID(ctx, taskUUID)
	if err != nil {
		return err
	}
	createdAt := replay.CreatedAt
	if createdAt.IsZero() {
		createdAt = time.Now().UTC()
	}
	const query = `INSERT INTO notification_replay_log (task_id, operator_id, operator_source, replay_reason, created_at) VALUES ($1,$2,$3,$4,$5)`
	_, err = r.db.ExecContext(ctx, query, task.ID, replay.OperatorID, replay.OperatorSource, replay.ReplayReason, createdAt)
	return err
}

func (r *Repository) ListReplayLogs(ctx context.Context, taskUUID string) ([]domain.NotificationReplayLog, error) {
	const query = `SELECT l.id, l.task_id, l.operator_id, l.operator_source, l.replay_reason, l.created_at
FROM notification_replay_log l
JOIN notification_task t ON t.id = l.task_id
WHERE t.task_uuid = $1
ORDER BY l.created_at DESC, l.id DESC`
	rows, err := r.db.QueryContext(ctx, query, taskUUID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanReplayLogs(rows)
}

func (r *Repository) MarkQueued(ctx context.Context, taskUUID string, queuedAt time.Time) (*domain.NotificationTask, error) {
	return r.updateTask(ctx, taskUUID, domain.NotificationTaskStatusQueued, `
UPDATE notification_task SET status = $4, queued_at = $5, updated_at = $5, version = version + 1
WHERE task_uuid = $1 AND status IN ($2, $3)
RETURNING id, task_uuid, biz_key, vendor_code, event_type, source_system, trace_id, request_method, target_url,
          request_headers, request_body, status, priority, retry_count, max_retry_count, next_retry_at,
          last_error_code, last_error_message, response_code, response_body_summary, accepted_at,
          queued_at, processing_at, success_at, failed_at, dead_at, created_at, updated_at, version`,
		[]any{taskUUID, domain.NotificationTaskStatusAccepted, domain.NotificationTaskStatusRetryWait, domain.NotificationTaskStatusQueued, queuedAt})
}

// MarkStuckQueued marks a stuck task as queued and increments retry_count.
// Used by StuckTaskScanner to requeue tasks that are stuck in ACCEPTED status.
func (r *Repository) MarkStuckQueued(ctx context.Context, taskUUID string, queuedAt time.Time) (*domain.NotificationTask, error) {
	return r.updateTask(ctx, taskUUID, domain.NotificationTaskStatusQueued, `
UPDATE notification_task SET status = $4, queued_at = $5, retry_count = retry_count + 1, updated_at = $5, version = version + 1
WHERE task_uuid = $1 AND status = $2
RETURNING id, task_uuid, biz_key, vendor_code, event_type, source_system, trace_id, request_method, target_url,
          request_headers, request_body, status, priority, retry_count, max_retry_count, next_retry_at,
          last_error_code, last_error_message, response_code, response_body_summary, accepted_at,
          queued_at, processing_at, success_at, failed_at, dead_at, created_at, updated_at, version`,
		[]any{taskUUID, domain.NotificationTaskStatusAccepted, domain.NotificationTaskStatusQueued, queuedAt})
}

func (r *Repository) MarkReplayQueued(ctx context.Context, taskUUID string, queuedAt time.Time) (*domain.NotificationTask, error) {
	return r.updateTask(ctx, taskUUID, domain.NotificationTaskStatusQueued, `
UPDATE notification_task SET status = $5, queued_at = $6, updated_at = $6, version = version + 1
WHERE task_uuid = $1 AND status IN ($2, $3, $4)
RETURNING id, task_uuid, biz_key, vendor_code, event_type, source_system, trace_id, request_method, target_url,
          request_headers, request_body, status, priority, retry_count, max_retry_count, next_retry_at,
          last_error_code, last_error_message, response_code, response_body_summary, accepted_at,
          queued_at, processing_at, success_at, failed_at, dead_at, created_at, updated_at, version`,
		[]any{taskUUID, domain.NotificationTaskStatusFailed, domain.NotificationTaskStatusDead, domain.NotificationTaskStatusRetryWait, domain.NotificationTaskStatusQueued, queuedAt})
}

func (r *Repository) MarkProcessing(ctx context.Context, taskUUID string, processingAt time.Time) (*domain.NotificationTask, error) {
	return r.updateTask(ctx, taskUUID, domain.NotificationTaskStatusProcessing, `
UPDATE notification_task SET status = $3, processing_at = $4, updated_at = $4, version = version + 1
WHERE task_uuid = $1 AND status IN ($2)
RETURNING id, task_uuid, biz_key, vendor_code, event_type, source_system, trace_id, request_method, target_url,
          request_headers, request_body, status, priority, retry_count, max_retry_count, next_retry_at,
          last_error_code, last_error_message, response_code, response_body_summary, accepted_at,
          queued_at, processing_at, success_at, failed_at, dead_at, created_at, updated_at, version`,
		[]any{taskUUID, domain.NotificationTaskStatusQueued, domain.NotificationTaskStatusProcessing, processingAt})
}

func (r *Repository) MarkSuccess(ctx context.Context, taskUUID string, responseCode *int, responseSummary string, successAt time.Time) (*domain.NotificationTask, error) {
	return r.updateTask(ctx, taskUUID, domain.NotificationTaskStatusSuccess, `
UPDATE notification_task SET status = $3, response_code = $4, response_body_summary = $5, success_at = $6, updated_at = $6, version = version + 1
WHERE task_uuid = $1 AND status IN ($2)
RETURNING id, task_uuid, biz_key, vendor_code, event_type, source_system, trace_id, request_method, target_url,
          request_headers, request_body, status, priority, retry_count, max_retry_count, next_retry_at,
          last_error_code, last_error_message, response_code, response_body_summary, accepted_at,
          queued_at, processing_at, success_at, failed_at, dead_at, created_at, updated_at, version`,
		[]any{taskUUID, domain.NotificationTaskStatusProcessing, domain.NotificationTaskStatusSuccess, responseCode, responseSummary, successAt})
}

func (r *Repository) MarkRetryWait(ctx context.Context, taskUUID string, retryCount int, nextRetryAt time.Time, errorCode, errorMessage string, failedAt time.Time) (*domain.NotificationTask, error) {
	return r.updateTask(ctx, taskUUID, domain.NotificationTaskStatusRetryWait, `
UPDATE notification_task SET status = $3, retry_count = $4, next_retry_at = $5, last_error_code = $6, last_error_message = $7, failed_at = $8, updated_at = $8, version = version + 1
WHERE task_uuid = $1 AND status IN ($2)
RETURNING id, task_uuid, biz_key, vendor_code, event_type, source_system, trace_id, request_method, target_url,
          request_headers, request_body, status, priority, retry_count, max_retry_count, next_retry_at,
          last_error_code, last_error_message, response_code, response_body_summary, accepted_at,
          queued_at, processing_at, success_at, failed_at, dead_at, created_at, updated_at, version`,
		[]any{taskUUID, domain.NotificationTaskStatusProcessing, domain.NotificationTaskStatusRetryWait, retryCount, nextRetryAt, errorCode, errorMessage, failedAt})
}

func (r *Repository) MarkFailed(ctx context.Context, taskUUID string, errorCode, errorMessage string, failedAt time.Time) (*domain.NotificationTask, error) {
	return r.updateTask(ctx, taskUUID, domain.NotificationTaskStatusFailed, `
UPDATE notification_task SET status = $3, last_error_code = $4, last_error_message = $5, failed_at = $6, updated_at = $6, version = version + 1
WHERE task_uuid = $1 AND status IN ($2)
RETURNING id, task_uuid, biz_key, vendor_code, event_type, source_system, trace_id, request_method, target_url,
          request_headers, request_body, status, priority, retry_count, max_retry_count, next_retry_at,
          last_error_code, last_error_message, response_code, response_body_summary, accepted_at,
          queued_at, processing_at, success_at, failed_at, dead_at, created_at, updated_at, version`,
		[]any{taskUUID, domain.NotificationTaskStatusProcessing, domain.NotificationTaskStatusFailed, errorCode, errorMessage, failedAt})
}

func (r *Repository) MarkDead(ctx context.Context, taskUUID string, retryCount int, errorCode, errorMessage string, deadAt time.Time) (*domain.NotificationTask, error) {
	return r.updateTask(ctx, taskUUID, domain.NotificationTaskStatusDead, `
UPDATE notification_task SET status = $4, retry_count = $5, last_error_code = $6, last_error_message = $7, dead_at = $8, updated_at = $8, version = version + 1
WHERE task_uuid = $1 AND status IN ($2, $3)
RETURNING id, task_uuid, biz_key, vendor_code, event_type, source_system, trace_id, request_method, target_url,
          request_headers, request_body, status, priority, retry_count, max_retry_count, next_retry_at,
          last_error_code, last_error_message, response_code, response_body_summary, accepted_at,
          queued_at, processing_at, success_at, failed_at, dead_at, created_at, updated_at, version`,
		[]any{taskUUID, domain.NotificationTaskStatusProcessing, domain.NotificationTaskStatusRetryWait, domain.NotificationTaskStatusDead, retryCount, errorCode, errorMessage, deadAt})
}

func (r *Repository) AppendAttemptLog(ctx context.Context, taskUUID string, attempt domain.NotificationAttemptLog) error {
	task, err := r.GetByTaskUUID(ctx, taskUUID)
	if err != nil {
		return err
	}
	requestHeaders, err := marshalJSON(attempt.RequestHeaders)
	if err != nil {
		return err
	}
	const query = `INSERT INTO notification_attempt_log (
    task_id, attempt_no, vendor_code, request_method, request_url,
    request_headers, request_body_summary, response_code, response_body_summary,
    result_type, error_type, error_code, error_message,
    started_at, finished_at, duration_ms, created_at
) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)`
	_, err = r.db.ExecContext(ctx, query,
		task.ID, attempt.AttemptNo, attempt.VendorCode, attempt.RequestMethod, attempt.RequestURL,
		requestHeaders, attempt.RequestBodySummary, attempt.ResponseCode, attempt.ResponseBodySummary,
		attempt.ResultType, nullableString(attempt.ErrorType), nullableString(attempt.ErrorCode), nullableString(attempt.ErrorMessage),
		attempt.StartedAt, attempt.FinishedAt, attempt.DurationMS, attempt.CreatedAt,
	)
	return err
}

func (r *Repository) updateTask(ctx context.Context, taskUUID string, nextStatus domain.NotificationTaskStatus, query string, args []any) (*domain.NotificationTask, error) {
	row := r.db.QueryRowContext(ctx, query, args...)
	task, err := scanTask(row)
	if err == nil {
		return task, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	existing, loadErr := r.GetByTaskUUID(ctx, taskUUID)
	if loadErr != nil {
		if errors.Is(loadErr, repository.ErrTaskNotFound) {
			return nil, repository.ErrTaskNotFound
		}
		return nil, loadErr
	}
	return nil, fmt.Errorf("%w: current=%s next=%s", errStateConflict, existing.Status, nextStatus)
}

func scanTask(scanner *sql.Row) (*domain.NotificationTask, error) {
	var (
		task                        domain.NotificationTask
		sourceSystem, traceID       sql.NullString
		nextRetryAt                 sql.NullTime
		lastErrorCode, lastErrorMsg sql.NullString
		responseCode                sql.NullInt64
		responseBodySummary         sql.NullString
		queuedAt, processingAt      sql.NullTime
		successAt, failedAt, deadAt sql.NullTime
		requestHeaders, requestBody []byte
	)
	var status string
	if err := scanner.Scan(
		&task.ID, &task.TaskUUID, &task.BizKey, &task.VendorCode, &task.EventType,
		&sourceSystem, &traceID, &task.RequestMethod, &task.TargetURL, &requestHeaders, &requestBody,
		&status, &task.Priority, &task.RetryCount, &task.MaxRetryCount, &nextRetryAt,
		&lastErrorCode, &lastErrorMsg, &responseCode, &responseBodySummary, &task.AcceptedAt,
		&queuedAt, &processingAt, &successAt, &failedAt, &deadAt, &task.CreatedAt, &task.UpdatedAt, &task.Version,
	); err != nil {
		return nil, err
	}
	task.Status = domain.NotificationTaskStatus(status)
	task.SourceSystem = sourceSystem.String
	task.TraceID = traceID.String
	task.NextRetryAt = nullTimePtr(nextRetryAt)
	task.LastErrorCode = lastErrorCode.String
	task.LastErrorMessage = lastErrorMsg.String
	task.ResponseCode = nullIntPtr(responseCode)
	task.ResponseBodySummary = responseBodySummary.String
	task.QueuedAt = nullTimePtr(queuedAt)
	task.ProcessingAt = nullTimePtr(processingAt)
	task.SuccessAt = nullTimePtr(successAt)
	task.FailedAt = nullTimePtr(failedAt)
	task.DeadAt = nullTimePtr(deadAt)
	task.RequestHeaders = map[string]string{}
	task.RequestBody = map[string]any{}
	_ = json.Unmarshal(requestHeaders, &task.RequestHeaders)
	_ = json.Unmarshal(requestBody, &task.RequestBody)
	return &task, nil
}

func scanTaskFromRows(rows *sql.Rows) (*domain.NotificationTask, error) {
	var (
		task                        domain.NotificationTask
		sourceSystem, traceID       sql.NullString
		nextRetryAt                 sql.NullTime
		lastErrorCode, lastErrorMsg sql.NullString
		responseCode                sql.NullInt64
		responseBodySummary         sql.NullString
		queuedAt, processingAt      sql.NullTime
		successAt, failedAt, deadAt sql.NullTime
		requestHeaders, requestBody []byte
	)
	var status string
	if err := rows.Scan(
		&task.ID, &task.TaskUUID, &task.BizKey, &task.VendorCode, &task.EventType,
		&sourceSystem, &traceID, &task.RequestMethod, &task.TargetURL, &requestHeaders, &requestBody,
		&status, &task.Priority, &task.RetryCount, &task.MaxRetryCount, &nextRetryAt,
		&lastErrorCode, &lastErrorMsg, &responseCode, &responseBodySummary, &task.AcceptedAt,
		&queuedAt, &processingAt, &successAt, &failedAt, &deadAt, &task.CreatedAt, &task.UpdatedAt, &task.Version,
	); err != nil {
		return nil, err
	}
	task.Status = domain.NotificationTaskStatus(status)
	task.SourceSystem = sourceSystem.String
	task.TraceID = traceID.String
	task.NextRetryAt = nullTimePtr(nextRetryAt)
	task.LastErrorCode = lastErrorCode.String
	task.LastErrorMessage = lastErrorMsg.String
	task.ResponseCode = nullIntPtr(responseCode)
	task.ResponseBodySummary = responseBodySummary.String
	task.QueuedAt = nullTimePtr(queuedAt)
	task.ProcessingAt = nullTimePtr(processingAt)
	task.SuccessAt = nullTimePtr(successAt)
	task.FailedAt = nullTimePtr(failedAt)
	task.DeadAt = nullTimePtr(deadAt)
	task.RequestHeaders = map[string]string{}
	task.RequestBody = map[string]any{}
	_ = json.Unmarshal(requestHeaders, &task.RequestHeaders)
	_ = json.Unmarshal(requestBody, &task.RequestBody)
	return &task, nil
}

func scanAttemptLogs(rows *sql.Rows) ([]domain.NotificationAttemptLog, error) {
	var result []domain.NotificationAttemptLog
	for rows.Next() {
		var (
			item                domain.NotificationAttemptLog
			requestHeaders      []byte
			responseCode        sql.NullInt64
			responseBodySummary sql.NullString
			errorType           sql.NullString
			errorCode           sql.NullString
			errorMessage        sql.NullString
		)
		var resultType string
		if err := rows.Scan(&item.ID, &item.TaskID, &item.AttemptNo, &item.VendorCode, &item.RequestMethod, &item.RequestURL,
			&requestHeaders, &item.RequestBodySummary, &responseCode, &responseBodySummary, &resultType,
			&errorType, &errorCode, &errorMessage, &item.StartedAt, &item.FinishedAt, &item.DurationMS, &item.CreatedAt); err != nil {
			return nil, err
		}
		item.ResultType = domain.NotificationDeliveryResultType(resultType)
		item.ResponseCode = nullIntPtr(responseCode)
		item.ResponseBodySummary = responseBodySummary.String
		item.ErrorType = errorType.String
		item.ErrorCode = errorCode.String
		item.ErrorMessage = errorMessage.String
		item.RequestHeaders = map[string]string{}
		_ = json.Unmarshal(requestHeaders, &item.RequestHeaders)
		result = append(result, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return result, nil
}

func scanReplayLogs(rows *sql.Rows) ([]domain.NotificationReplayLog, error) {
	var result []domain.NotificationReplayLog
	for rows.Next() {
		var item domain.NotificationReplayLog
		if err := rows.Scan(&item.ID, &item.TaskID, &item.OperatorID, &item.OperatorSource, &item.ReplayReason, &item.CreatedAt); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return result, nil
}

func marshalJSON(value any) ([]byte, error) {
	if value == nil {
		return []byte("{}"), nil
	}
	return json.Marshal(value)
}
func nullableString(value string) any {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	return value
}
func nullTimePtr(v sql.NullTime) *time.Time {
	if !v.Valid {
		return nil
	}
	t := v.Time
	return &t
}
func nullIntPtr(v sql.NullInt64) *int {
	if !v.Valid {
		return nil
	}
	i := int(v.Int64)
	return &i
}
func nonEmpty(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}
func maxRetryCount(value int) int {
	if value <= 0 {
		return defaultMaxRetryCount
	}
	return value
}

// DequeueNextQueuedTask fetches the next task ready for processing from the QUEUED status.
// It atomically selects and locks a row to prevent concurrent processing.
func (r *Repository) DequeueNextQueuedTask(ctx context.Context, now time.Time) (*domain.NotificationTask, error) {
	// Query for tasks in QUEUED status, ordered by priority (desc) then accepted_at (asc)
	// Use FOR UPDATE SKIP LOCKED to prevent concurrent workers from picking the same task
	const query = `SELECT id, task_uuid, biz_key, vendor_code, event_type, source_system, trace_id, request_method, target_url,
	       request_headers, request_body, status, priority, retry_count, max_retry_count, next_retry_at,
	       last_error_code, last_error_message, response_code, response_body_summary, accepted_at,
	       queued_at, processing_at, success_at, failed_at, dead_at, created_at, updated_at, version
	FROM notification_task
	WHERE status = $1
	ORDER BY priority DESC, accepted_at ASC
	LIMIT 1
	FOR UPDATE SKIP LOCKED`
	row := r.db.QueryRowContext(ctx, query, domain.NotificationTaskStatusQueued)
	task, err := scanTask(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return task, nil
}

// DequeueNextRetryTask fetches the next retry task that is ready (next_retry_at <= now).
// It atomically selects and locks a row to prevent concurrent workers from picking the same task.
func (r *Repository) DequeueNextRetryTask(ctx context.Context, now time.Time) (*domain.NotificationTask, error) {
	const query = `SELECT id, task_uuid, biz_key, vendor_code, event_type, source_system, trace_id, request_method, target_url,
	       request_headers, request_body, status, priority, retry_count, max_retry_count, next_retry_at,
	       last_error_code, last_error_message, response_code, response_body_summary, accepted_at,
	       queued_at, processing_at, success_at, failed_at, dead_at, created_at, updated_at, version
	FROM notification_task
	WHERE status = $1 AND next_retry_at <= $2
	ORDER BY next_retry_at ASC, priority DESC, accepted_at ASC
	LIMIT 1
	FOR UPDATE SKIP LOCKED`
	row := r.db.QueryRowContext(ctx, query, domain.NotificationTaskStatusRetryWait, now)
	task, err := scanTask(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return task, nil
}
