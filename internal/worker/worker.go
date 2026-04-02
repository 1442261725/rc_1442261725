package worker

import (
	"context"
	"sync"
	"time"

	"rightcapital/internal/domain"
	"rightcapital/internal/repository"

	"go.uber.org/zap"
)

type executorRunner interface {
	Execute(ctx context.Context, task *domain.NotificationTask) error
}

// DeliveryWorkerConfig holds configuration for delivery worker.
type DeliveryWorkerConfig struct {
	WorkerCount int // Number of concurrent worker goroutines
}

// DeliveryWorker manages concurrent message consumption from database.
type DeliveryWorker struct {
	log         *zap.Logger
	repo        repository.NotificationTaskRepository
	executor    executorRunner
	limiter     *VendorLimiter
	workerCount int
}

// NewDeliveryWorker creates a new delivery worker with specified concurrency.
func NewDeliveryWorker(log *zap.Logger, repo repository.NotificationTaskRepository, executor executorRunner, limiter *VendorLimiter, workerCount int) *DeliveryWorker {
	if workerCount <= 0 {
		workerCount = 4 // Default to 4 concurrent workers
	}
	return &DeliveryWorker{
		log:         log,
		repo:        repo,
		executor:    executor,
		limiter:     limiter,
		workerCount: workerCount,
	}
}

// Run starts the worker pool. It blocks until context is cancelled or an error occurs.
func (w *DeliveryWorker) Run(ctx context.Context) error {
	// Start retry forwarder in background
	go w.runRetryForwarder(ctx)

	// Start multiple worker goroutines for concurrent message processing
	var wg sync.WaitGroup
	errCh := make(chan error, w.workerCount)

	for i := 0; i < w.workerCount; i++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			if err := w.runWorker(ctx, workerID); err != nil && ctx.Err() == nil {
				w.log.Error("worker stopped with error", zap.Int("worker_id", workerID), zap.String("error", err.Error()))
				select {
				case errCh <- err:
				default:
				}
			}
		}(i)
	}

	// Wait for context cancellation or first error
	select {
	case <-ctx.Done():
		wg.Wait()
		return nil
	case err := <-errCh:
		return err
	}
}

// runWorker is a single worker goroutine that consumes messages from the database.
func (w *DeliveryWorker) runWorker(ctx context.Context, workerID int) error {
	w.log.Info("worker started", zap.Int("worker_id", workerID))
	defer w.log.Info("worker stopped", zap.Int("worker_id", workerID))

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		// Dequeue next task from database
		task, err := w.repo.DequeueNextQueuedTask(ctx, time.Now().UTC())
		if err != nil {
			w.log.Error("failed to dequeue task", zap.Int("worker_id", workerID), zap.String("error", err.Error()))
			time.Sleep(100 * time.Millisecond) // Back off on error
			continue
		}
		if task == nil {
			// No task available, wait before polling again
			time.Sleep(50 * time.Millisecond)
			continue
		}

		// Acquire vendor-specific semaphore for rate limiting
		release, err := w.limiter.Acquire(ctx, task.VendorCode)
		if err != nil {
			// Limiter acquire only fails when context is cancelled (service shutdown).
			// Leave the task in QUEUED status for retry after restart.
			w.log.Error("limiter acquire failed (context cancelled?), leaving task for retry",
				zap.String("task_id", task.TaskUUID),
				zap.String("error", err.Error()),
			)
			continue
		}

		if err := w.executor.Execute(ctx, task); err != nil {
			release()
			w.log.Error("delivery execution failed", zap.String("task_id", task.TaskUUID), zap.String("error", err.Error()))
			// Note: Executor already handles all failure scenarios:
			// - Retryable failures: MarkRetryWait
			// - Non-retryable failures: MarkFailed/MarkDead
			// Database state is already updated, no need for ack
			continue
		}
		release()
	}
}

func (w *DeliveryWorker) runRetryForwarder(ctx context.Context) {
	// Poll retry tasks from database every 100ms
	rateLimiter := time.NewTicker(100 * time.Millisecond)
	defer rateLimiter.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-rateLimiter.C:
		}

		now := time.Now().UTC()
		task, err := w.repo.DequeueNextRetryTask(ctx, now)
		if err != nil {
			w.log.Error("failed to dequeue retry task", zap.String("error", err.Error()))
			continue
		}
		if task == nil {
			// No retry task available
			continue
		}

		// Wait until the task is ready (in case of clock skew)
		if task.NextRetryAt != nil {
			if wait := time.Until(*task.NextRetryAt); wait > 0 {
				select {
				case <-ctx.Done():
					return
				case <-time.After(wait):
				}
			}
		}

		// Mark as queued for processing
		queuedTask, err := w.repo.MarkQueued(ctx, task.TaskUUID, time.Now().UTC())
		if err != nil {
			w.log.Error("failed to mark retry task as queued",
				zap.String("task_id", task.TaskUUID),
				zap.String("error", err.Error()),
			)
			continue
		}

		w.log.Info("moved retry task to queued",
			zap.String("task_id", queuedTask.TaskUUID),
			zap.String("biz_key", queuedTask.BizKey),
			zap.Int("retry_count", queuedTask.RetryCount),
		)
	}
}
