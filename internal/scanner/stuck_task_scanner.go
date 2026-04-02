package scanner

import (
	"context"
	"time"

	"rightcapital/internal/domain"
	"rightcapital/internal/repository"

	"go.uber.org/zap"
)

// StuckTaskScanner scans for tasks stuck in ACCEPTED and PROCESSING status and requeues them.
// This handles the edge case where database write succeeds but queue publish fails,
// or where a worker crashes without proper acknowledgment.
type StuckTaskScanner struct {
	repo         repository.NotificationTaskRepository
	logger       *zap.Logger
	scanInterval time.Duration
	stuckThreshold time.Duration
}

// NewStuckTaskScanner creates a new scanner instance.
func NewStuckTaskScanner(
	repo repository.NotificationTaskRepository,
	logger *zap.Logger,
	scanInterval time.Duration,
	stuckThreshold time.Duration,
) *StuckTaskScanner {
	return &StuckTaskScanner{
		repo:           repo,
		logger:         logger,
		scanInterval:   scanInterval,
		stuckThreshold: stuckThreshold,
	}
}

// Run starts the scanning loop. It runs until the context is cancelled.
func (s *StuckTaskScanner) Run(ctx context.Context) error {
	ticker := time.NewTicker(s.scanInterval)
	defer ticker.Stop()

	s.logger.Info("stuck task scanner started",
		zap.Duration("scan_interval", s.scanInterval),
		zap.Duration("stuck_threshold", s.stuckThreshold),
	)

	for {
		select {
		case <-ctx.Done():
			s.logger.Info("stuck task scanner stopped")
			return ctx.Err()
		case <-ticker.C:
			if err := s.scanAndRequeue(ctx); err != nil {
				s.logger.Error("stuck task scanner scan failed", zap.String("error", err.Error()))
			}
		}
	}
}

// scanAndRequeue scans for stuck tasks and requeues them.
func (s *StuckTaskScanner) scanAndRequeue(ctx context.Context) error {
	cutoff := time.Now().UTC().Add(-s.stuckThreshold)

	// Scan for tasks stuck in ACCEPTED status (intake succeeded but queue publish failed)
	acceptedFilter := domain.NotificationTaskQueryFilter{
		Statuses: []domain.NotificationTaskStatus{domain.NotificationTaskStatusAccepted},
		To:       &cutoff,
		Limit:    100,
	}

	tasks, err := s.repo.ListTasksByFilter(ctx, acceptedFilter)
	if err != nil {
		return err
	}

	if len(tasks) > 0 {
		s.logger.Info("found stuck tasks in ACCEPTED status", zap.Int("count", len(tasks)))

		requeued := 0
		for _, task := range tasks {
			if err := s.requeueAcceptedTask(ctx, &task); err != nil {
				s.logger.Error("failed to requeue stuck task",
					zap.String("task_id", task.TaskUUID),
					zap.String("biz_key", task.BizKey),
					zap.String("error", err.Error()),
				)
				continue
			}
			requeued++
		}

		s.logger.Info("requeued stuck tasks in ACCEPTED status",
			zap.Int("found", len(tasks)),
			zap.Int("requeued", requeued),
		)
	}

	// Scan for tasks stuck in PROCESSING status (worker crashed without ack/nack)
	processingFilter := domain.NotificationTaskQueryFilter{
		Statuses: []domain.NotificationTaskStatus{domain.NotificationTaskStatusProcessing},
		To:       &cutoff,
		Limit:    100,
	}

	tasks, err = s.repo.ListTasksByFilter(ctx, processingFilter)
	if err != nil {
		return err
	}

	if len(tasks) > 0 {
		s.logger.Info("found stuck tasks in PROCESSING status", zap.Int("count", len(tasks)))

		requeued := 0
		for _, task := range tasks {
			if err := s.requeueProcessingTask(ctx, &task); err != nil {
				s.logger.Error("failed to requeue stuck processing task",
					zap.String("task_id", task.TaskUUID),
					zap.String("biz_key", task.BizKey),
					zap.String("error", err.Error()),
				)
				continue
			}
			requeued++
		}

		s.logger.Info("requeued stuck tasks in PROCESSING status",
			zap.Int("found", len(tasks)),
			zap.Int("requeued", requeued),
		)
	}

	return nil
}

// requeueAcceptedTask attempts to requeue a single stuck task in ACCEPTED status.
func (s *StuckTaskScanner) requeueAcceptedTask(ctx context.Context, task *domain.NotificationTask) error {
	// Double-check the task is still in ACCEPTED status
	// Re-fetch the latest state to avoid stale read
	latestTask, err := s.repo.GetByTaskUUID(ctx, task.TaskUUID)
	if err != nil {
		return err
	}
	if latestTask.Status != domain.NotificationTaskStatusAccepted {
		// Task already processed by another goroutine or normal flow
		s.logger.Info("task no longer in ACCEPTED status, skipping",
			zap.String("task_id", task.TaskUUID),
			zap.String("current_status", string(latestTask.Status)),
		)
		return nil
	}

	// Mark as queued and increment retry count (uses optimistic locking via version check in SQL repo)
	queuedTask, err := s.repo.MarkStuckQueued(ctx, task.TaskUUID, time.Now().UTC())
	if err != nil {
		s.logger.Info("failed to mark stuck task queued (may be already queued)",
			zap.String("task_id", task.TaskUUID),
			zap.String("error", err.Error()),
		)
		return err
	}

	// Task is now in QUEUED status and will be picked up by worker
	s.logger.Info("requeued stuck task in ACCEPTED status",
		zap.String("task_id", queuedTask.TaskUUID),
		zap.String("biz_key", queuedTask.BizKey),
		zap.String("vendor_code", queuedTask.VendorCode),
	)

	return nil
}

// requeueProcessingTask attempts to requeue a single stuck task in PROCESSING status.
// This happens when a worker crashes without proper acknowledgment.
func (s *StuckTaskScanner) requeueProcessingTask(ctx context.Context, task *domain.NotificationTask) error {
	// Double-check the task is still in PROCESSING status
	// Re-fetch the latest state to avoid stale read
	latestTask, err := s.repo.GetByTaskUUID(ctx, task.TaskUUID)
	if err != nil {
		return err
	}
	if latestTask.Status != domain.NotificationTaskStatusProcessing {
		// Task already processed by another goroutine or normal flow
		s.logger.Info("task no longer in PROCESSING status, skipping",
			zap.String("task_id", task.TaskUUID),
			zap.String("current_status", string(latestTask.Status)),
		)
		return nil
	}

	// Mark as queued and increment retry count (uses optimistic locking via version check in SQL repo)
	// Note: We use MarkStuckQueued to increment retry count to track recovery attempts
	queuedTask, err := s.repo.MarkStuckQueued(ctx, task.TaskUUID, time.Now().UTC())
	if err != nil {
		s.logger.Info("failed to mark processing task queued (may be already queued)",
			zap.String("task_id", task.TaskUUID),
			zap.String("error", err.Error()),
		)
		return err
	}

	// Task is now in QUEUED status and will be picked up by worker
	s.logger.Info("requeued stuck task in PROCESSING status",
		zap.String("task_id", queuedTask.TaskUUID),
		zap.String("biz_key", queuedTask.BizKey),
		zap.String("vendor_code", queuedTask.VendorCode),
	)

	return nil
}
