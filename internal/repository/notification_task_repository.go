package repository

import (
	"context"
	"errors"
	"time"

	"rightcapital/internal/domain"
)

var ErrTaskNotFound = errors.New("notification task not found")

// NotificationTaskRepository is the persistence contract used by intake and delivery flows.
type NotificationTaskRepository interface {
	Create(ctx context.Context, input domain.CreateTaskInput) (*domain.NotificationTask, bool, error)
	GetByTaskUUID(ctx context.Context, taskUUID string) (*domain.NotificationTask, error)
	GetByBusinessKey(ctx context.Context, bizKey, vendorCode, eventType string) (*domain.NotificationTask, error)
	ListAttemptLogs(ctx context.Context, taskUUID string) ([]domain.NotificationAttemptLog, error)
	ListTasksByFilter(ctx context.Context, filter domain.NotificationTaskQueryFilter) ([]domain.NotificationTask, error)
	ListReplayLogs(ctx context.Context, taskUUID string) ([]domain.NotificationReplayLog, error)
	MarkQueued(ctx context.Context, taskUUID string, queuedAt time.Time) (*domain.NotificationTask, error)
	// MarkStuckQueued marks a stuck task as queued and increments retry_count.
	// Used by StuckTaskScanner to requeue tasks that are stuck in ACCEPTED status.
	MarkStuckQueued(ctx context.Context, taskUUID string, queuedAt time.Time) (*domain.NotificationTask, error)
	MarkReplayQueued(ctx context.Context, taskUUID string, queuedAt time.Time) (*domain.NotificationTask, error)
	MarkProcessing(ctx context.Context, taskUUID string, processingAt time.Time) (*domain.NotificationTask, error)
	MarkSuccess(ctx context.Context, taskUUID string, responseCode *int, responseSummary string, successAt time.Time) (*domain.NotificationTask, error)
	MarkRetryWait(ctx context.Context, taskUUID string, retryCount int, nextRetryAt time.Time, errorCode, errorMessage string, failedAt time.Time) (*domain.NotificationTask, error)
	MarkFailed(ctx context.Context, taskUUID string, errorCode, errorMessage string, failedAt time.Time) (*domain.NotificationTask, error)
	MarkDead(ctx context.Context, taskUUID string, retryCount int, errorCode, errorMessage string, deadAt time.Time) (*domain.NotificationTask, error)
	AppendAttemptLog(ctx context.Context, taskUUID string, attempt domain.NotificationAttemptLog) error
	AppendReplayLog(ctx context.Context, taskUUID string, replay domain.NotificationReplayLog) error
	// DequeueNextQueuedTask fetches the next task ready for processing.
	// Returns nil if no task is available.
	DequeueNextQueuedTask(ctx context.Context, now time.Time) (*domain.NotificationTask, error)
	// DequeueNextRetryTask fetches the next retry task that is ready (next_retry_at <= now).
	// Returns nil if no task is available.
	DequeueNextRetryTask(ctx context.Context, now time.Time) (*domain.NotificationTask, error)
}