package memory

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"rightcapital/internal/domain"
	"rightcapital/internal/repository"
)

type NotificationTaskRepository struct {
	mu          sync.RWMutex
	nextID      int64
	tasksByID   map[string]*domain.NotificationTask
	businessKey map[string]string
	attempts    map[string][]domain.NotificationAttemptLog
	replays     map[string][]domain.NotificationReplayLog
}

func NewNotificationTaskRepository() *NotificationTaskRepository {
	return &NotificationTaskRepository{
		nextID:      1,
		tasksByID:   make(map[string]*domain.NotificationTask),
		businessKey: make(map[string]string),
		attempts:    make(map[string][]domain.NotificationAttemptLog),
		replays:     make(map[string][]domain.NotificationReplayLog),
	}
}

func (r *NotificationTaskRepository) Create(_ context.Context, input domain.CreateTaskInput) (*domain.NotificationTask, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	key := composeBusinessKey(input.BizKey, input.VendorCode, input.EventType)
	if taskID, ok := r.businessKey[key]; ok {
		return cloneTask(r.tasksByID[taskID]), false, nil
	}

	now := input.AcceptedAt
	if now.IsZero() {
		now = time.Now().UTC()
	}

	task := &domain.NotificationTask{
		ID:             r.nextID,
		TaskUUID:       input.TaskUUID,
		BizKey:         input.BizKey,
		VendorCode:     input.VendorCode,
		EventType:      input.EventType,
		SourceSystem:   input.SourceSystem,
		TraceID:        input.TraceID,
		RequestMethod:  nonEmpty(input.RequestMethod, "POST"),
		TargetURL:      input.TargetURL,
		RequestHeaders: cloneStringMap(input.RequestHeaders),
		RequestBody:    cloneAnyMap(input.RequestBody),
		Status:         domain.NotificationTaskStatusAccepted,
		Priority:       input.Priority,
		RetryCount:     0,
		MaxRetryCount:  maxRetryCount(input.MaxRetryCount),
		AcceptedAt:     now,
		CreatedAt:      now,
		UpdatedAt:      now,
		Version:        1,
	}

	r.tasksByID[task.TaskUUID] = task
	r.businessKey[key] = task.TaskUUID
	r.nextID++

	return cloneTask(task), true, nil
}

func (r *NotificationTaskRepository) GetByTaskUUID(_ context.Context, taskUUID string) (*domain.NotificationTask, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	task, ok := r.tasksByID[taskUUID]
	if !ok {
		return nil, repository.ErrTaskNotFound
	}
	return cloneTask(task), nil
}

func (r *NotificationTaskRepository) GetByBusinessKey(_ context.Context, bizKey, vendorCode, eventType string) (*domain.NotificationTask, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	taskID, ok := r.businessKey[composeBusinessKey(bizKey, vendorCode, eventType)]
	if !ok {
		return nil, repository.ErrTaskNotFound
	}
	return cloneTask(r.tasksByID[taskID]), nil
}

func (r *NotificationTaskRepository) ListTasksByFilter(_ context.Context, filter domain.NotificationTaskQueryFilter) ([]domain.NotificationTask, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	limit := filter.Limit
	if limit <= 0 {
		limit = 100
	}
	statuses := make(map[domain.NotificationTaskStatus]struct{}, len(filter.Statuses))
	for _, status := range filter.Statuses {
		statuses[status] = struct{}{}
	}
	vendor := strings.TrimSpace(strings.ToLower(filter.VendorCode))

	items := make([]domain.NotificationTask, 0)
	for _, task := range r.tasksByID {
		if vendor != "" && strings.ToLower(task.VendorCode) != vendor {
			continue
		}
		if len(statuses) > 0 {
			if _, ok := statuses[task.Status]; !ok {
				continue
			}
		}
		if filter.From != nil && terminalTime(task).Before(filter.From.UTC()) {
			continue
		}
		if filter.To != nil && terminalTime(task).After(filter.To.UTC()) {
			continue
		}
		items = append(items, *cloneTask(task))
	}

	sort.Slice(items, func(i, j int) bool {
		return terminalTime(&items[i]).After(terminalTime(&items[j]))
	})
	if len(items) > limit {
		items = items[:limit]
	}
	return items, nil
}
func (r *NotificationTaskRepository) ListAttemptLogs(_ context.Context, taskUUID string) ([]domain.NotificationAttemptLog, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	attempts := r.attempts[taskUUID]
	result := make([]domain.NotificationAttemptLog, len(attempts))
	copy(result, attempts)
	return result, nil
}

func (r *NotificationTaskRepository) AppendReplayLog(_ context.Context, taskUUID string, replay domain.NotificationReplayLog) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	task, err := r.requireTask(taskUUID)
	if err != nil {
		return err
	}
	replay.TaskID = task.ID
	if replay.CreatedAt.IsZero() {
		replay.CreatedAt = time.Now().UTC()
	}
	replay.ID = int64(len(r.replays[taskUUID]) + 1)
	r.replays[taskUUID] = append(r.replays[taskUUID], replay)
	return nil
}

func (r *NotificationTaskRepository) ListReplayLogs(_ context.Context, taskUUID string) ([]domain.NotificationReplayLog, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	items := r.replays[taskUUID]
	result := make([]domain.NotificationReplayLog, len(items))
	copy(result, items)
	return result, nil
}

func (r *NotificationTaskRepository) MarkQueued(_ context.Context, taskUUID string, queuedAt time.Time) (*domain.NotificationTask, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	task, err := r.requireTask(taskUUID)
	if err != nil {
		return nil, err
	}
	task.Status = domain.NotificationTaskStatusQueued
	task.QueuedAt = timePtr(queuedAt)
	task.UpdatedAt = queuedAt
	task.Version++
	return cloneTask(task), nil
}

// MarkStuckQueued marks a stuck task as queued and increments retry_count.
func (r *NotificationTaskRepository) MarkStuckQueued(_ context.Context, taskUUID string, queuedAt time.Time) (*domain.NotificationTask, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	task, err := r.requireTask(taskUUID)
	if err != nil {
		return nil, err
	}
	task.Status = domain.NotificationTaskStatusQueued
	task.QueuedAt = timePtr(queuedAt)
	task.RetryCount++
	task.UpdatedAt = queuedAt
	task.Version++
	return cloneTask(task), nil
}

func (r *NotificationTaskRepository) MarkReplayQueued(_ context.Context, taskUUID string, queuedAt time.Time) (*domain.NotificationTask, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	task, err := r.requireTask(taskUUID)
	if err != nil {
		return nil, err
	}
	task.Status = domain.NotificationTaskStatusQueued
	task.QueuedAt = timePtr(queuedAt)
	task.UpdatedAt = queuedAt
	task.Version++
	return cloneTask(task), nil
}

func (r *NotificationTaskRepository) MarkProcessing(_ context.Context, taskUUID string, processingAt time.Time) (*domain.NotificationTask, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	task, err := r.requireTask(taskUUID)
	if err != nil {
		return nil, err
	}
	task.Status = domain.NotificationTaskStatusProcessing
	task.ProcessingAt = timePtr(processingAt)
	task.UpdatedAt = processingAt
	task.Version++
	return cloneTask(task), nil
}

func (r *NotificationTaskRepository) MarkSuccess(_ context.Context, taskUUID string, responseCode *int, responseSummary string, successAt time.Time) (*domain.NotificationTask, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	task, err := r.requireTask(taskUUID)
	if err != nil {
		return nil, err
	}
	task.Status = domain.NotificationTaskStatusSuccess
	task.ResponseCode = responseCode
	task.ResponseBodySummary = responseSummary
	task.SuccessAt = timePtr(successAt)
	task.UpdatedAt = successAt
	task.Version++
	return cloneTask(task), nil
}

func (r *NotificationTaskRepository) MarkRetryWait(_ context.Context, taskUUID string, retryCount int, nextRetryAt time.Time, errorCode, errorMessage string, failedAt time.Time) (*domain.NotificationTask, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	task, err := r.requireTask(taskUUID)
	if err != nil {
		return nil, err
	}
	task.Status = domain.NotificationTaskStatusRetryWait
	task.RetryCount = retryCount
	task.NextRetryAt = timePtr(nextRetryAt)
	task.LastErrorCode = errorCode
	task.LastErrorMessage = errorMessage
	task.FailedAt = timePtr(failedAt)
	task.UpdatedAt = failedAt
	task.Version++
	return cloneTask(task), nil
}

func (r *NotificationTaskRepository) MarkFailed(_ context.Context, taskUUID string, errorCode, errorMessage string, failedAt time.Time) (*domain.NotificationTask, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	task, err := r.requireTask(taskUUID)
	if err != nil {
		return nil, err
	}
	task.Status = domain.NotificationTaskStatusFailed
	task.LastErrorCode = errorCode
	task.LastErrorMessage = errorMessage
	task.FailedAt = timePtr(failedAt)
	task.UpdatedAt = failedAt
	task.Version++
	return cloneTask(task), nil
}

func (r *NotificationTaskRepository) MarkDead(_ context.Context, taskUUID string, retryCount int, errorCode, errorMessage string, deadAt time.Time) (*domain.NotificationTask, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	task, err := r.requireTask(taskUUID)
	if err != nil {
		return nil, err
	}
	task.Status = domain.NotificationTaskStatusDead
	task.RetryCount = retryCount
	task.LastErrorCode = errorCode
	task.LastErrorMessage = errorMessage
	task.DeadAt = timePtr(deadAt)
	task.UpdatedAt = deadAt
	task.Version++
	return cloneTask(task), nil
}

func (r *NotificationTaskRepository) AppendAttemptLog(_ context.Context, taskUUID string, attempt domain.NotificationAttemptLog) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, err := r.requireTask(taskUUID); err != nil {
		return err
	}
	r.attempts[taskUUID] = append(r.attempts[taskUUID], attempt)
	return nil
}

func (r *NotificationTaskRepository) requireTask(taskUUID string) (*domain.NotificationTask, error) {
	task, ok := r.tasksByID[taskUUID]
	if !ok {
		return nil, repository.ErrTaskNotFound
	}
	return task, nil
}

func composeBusinessKey(bizKey, vendorCode, eventType string) string {
	return bizKey + "::" + vendorCode + "::" + eventType
}

func cloneTask(task *domain.NotificationTask) *domain.NotificationTask {
	if task == nil {
		return nil
	}
	clone := *task
	clone.RequestHeaders = cloneStringMap(task.RequestHeaders)
	clone.RequestBody = cloneAnyMap(task.RequestBody)
	return &clone
}

func cloneStringMap(src map[string]string) map[string]string {
	if src == nil {
		return map[string]string{}
	}
	dst := make(map[string]string, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func cloneAnyMap(src map[string]any) map[string]any {
	if src == nil {
		return map[string]any{}
	}
	dst := make(map[string]any, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func nonEmpty(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

func maxRetryCount(value int) int {
	if value <= 0 {
		return 6
	}
	return value
}

func timePtr(value time.Time) *time.Time {
	return &value
}

func terminalTime(task *domain.NotificationTask) time.Time {
	if task == nil {
		return time.Time{}
	}
	if task.DeadAt != nil {
		return task.DeadAt.UTC()
	}
	if task.FailedAt != nil {
		return task.FailedAt.UTC()
	}
	if task.UpdatedAt.IsZero() {
		return task.CreatedAt.UTC()
	}
	return task.UpdatedAt.UTC()
}

// DequeueNextQueuedTask fetches the next task ready for processing.
func (r *NotificationTaskRepository) DequeueNextQueuedTask(_ context.Context, now time.Time) (*domain.NotificationTask, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	// Find all queued tasks and sort by priority (desc) then accepted_at (asc)
	var candidates []*domain.NotificationTask
	for _, task := range r.tasksByID {
		if task.Status == domain.NotificationTaskStatusQueued {
			candidates = append(candidates, cloneTask(task))
		}
	}

	if len(candidates) == 0 {
		return nil, nil
	}

	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].Priority != candidates[j].Priority {
			return candidates[i].Priority > candidates[j].Priority
		}
		return candidates[i].AcceptedAt.Before(candidates[j].AcceptedAt)
	})

	// Return the highest priority task
	return candidates[0], nil
}

// DequeueNextRetryTask fetches the next retry task that is ready (next_retry_at <= now).
func (r *NotificationTaskRepository) DequeueNextRetryTask(_ context.Context, now time.Time) (*domain.NotificationTask, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	// Find all retry tasks that are ready
	var candidates []*domain.NotificationTask
	for _, task := range r.tasksByID {
		if task.Status == domain.NotificationTaskStatusRetryWait {
			if task.NextRetryAt != nil && !task.NextRetryAt.After(now) {
				candidates = append(candidates, cloneTask(task))
			}
		}
	}

	if len(candidates) == 0 {
		return nil, nil
	}

	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].NextRetryAt.Before(*candidates[j].NextRetryAt)
	})

	// Return the earliest ready task
	return candidates[0], nil
}
