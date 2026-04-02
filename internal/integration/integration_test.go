package integration_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"rightcapital/internal/adapter"
	"rightcapital/internal/config"
	"rightcapital/internal/delivery"
	"rightcapital/internal/domain"
	metrics "rightcapital/internal/observability/metrics"
	"rightcapital/internal/repository/memory"
	"rightcapital/internal/service/intake"
	"rightcapital/internal/service/ops"
	"rightcapital/internal/worker"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

func createTestLogger() *zap.Logger {
	core, _ := observer.New(zap.ErrorLevel)
	return zap.New(core)
}

// TestIntegration_FullDeliveryLifecycle tests the complete notification delivery flow:
// Intake -> Queued -> Processing -> Success
func TestIntegration_FullDeliveryLifecycle(t *testing.T) {
	// Setup
	repo := memory.NewNotificationTaskRepository()
	registry := adapter.NewRegistry(delivery.TimeoutConfig{})
	metricsSvc := metrics.New()
	logger := createTestLogger()

	intakeSvc := intake.NewService(repo, registry, metricsSvc)
	executor := worker.NewExecutor(repo, registry, delivery.NewHTTPClient(), metricsSvc)
	limiter := worker.NewVendorLimiter(config.OutboundConfig{
		DefaultConcurrency: 8,
	})
	workerSvc := worker.NewDeliveryWorker(logger, repo, executor, limiter, 4)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Start worker in background
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = workerSvc.Run(ctx)
	}()

	// Create notification request
	req := intake.CreateNotificationRequest{
		VendorCode: "mock-success",
		EventType:  "subscription_paid",
		BizKey:     "biz-integration-001",
		Payload: map[string]any{
			"userId": 123,
			"status": "paid",
		},
	}

	// Step 1: Intake - Create notification
	resp, created, err := intakeSvc.Create(ctx, req)
	if err != nil {
		t.Fatalf("intake create failed: %v", err)
	}
	if !created {
		t.Fatal("expected new task to be created")
	}
	if resp.TaskID == "" {
		t.Fatal("expected task ID in response")
	}

	t.Logf("created task: %s", resp.TaskID)

	// Wait for processing
	time.Sleep(500 * time.Millisecond)

	// Step 2: Verify task completed successfully
	task, getErr := repo.GetByTaskUUID(ctx, resp.TaskID)
	if getErr != nil {
		t.Fatalf("get task failed: %v", getErr)
	}

	if task.Status != domain.NotificationTaskStatusSuccess {
		t.Fatalf("expected status SUCCESS, got %s", task.Status)
	}

	// Step 3: Verify attempt logs exist (at least 1 attempt)
	attempts, listErr := repo.ListAttemptLogs(ctx, resp.TaskID)
	if listErr != nil {
		t.Fatalf("list attempts failed: %v", listErr)
	}
	if len(attempts) < 1 {
		t.Fatalf("expected at least 1 attempt, got %d", len(attempts))
	}
	if attempts[0].ResultType != domain.NotificationDeliveryResultTypeSuccess {
		t.Fatalf("expected success result, got %s", attempts[0].ResultType)
	}

	t.Logf("task completed successfully with %d attempt(s)", len(attempts))
}

// TestIntegration_RetryMechanism tests automatic retry for transient failures
func TestIntegration_RetryMechanism(t *testing.T) {
	// Setup
	repo := memory.NewNotificationTaskRepository()
	registry := adapter.NewRegistry(delivery.TimeoutConfig{})
	metricsSvc := metrics.New()
	logger := createTestLogger()

	intakeSvc := intake.NewService(repo, registry, metricsSvc)
	executor := worker.NewExecutor(repo, registry, delivery.NewHTTPClient(), metricsSvc)
	limiter := worker.NewVendorLimiter(config.OutboundConfig{
		DefaultConcurrency: 8,
	})
	workerSvc := worker.NewDeliveryWorker(logger, repo, executor, limiter, 4)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// Start worker in background
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = workerSvc.Run(ctx)
	}()

	// Create notification with mock-retry (always returns 5xx)
	req := intake.CreateNotificationRequest{
		VendorCode: "mock-retry",
		EventType:  "order_created",
		BizKey:     "biz-integration-retry-001",
		Payload: map[string]any{
			"orderId": 999,
		},
	}

	resp, created, err := intakeSvc.Create(ctx, req)
	if err != nil {
		t.Fatalf("intake create failed: %v", err)
	}
	if !created {
		t.Fatal("expected new task to be created")
	}

	t.Logf("created task for retry test: %s", resp.TaskID)

	// Wait for initial processing and first retry
	time.Sleep(2 * time.Second)

	// Verify task entered RETRY_WAIT status
	task, getErr := repo.GetByTaskUUID(ctx, resp.TaskID)
	if getErr != nil {
		t.Fatalf("get task failed: %v", getErr)
	}

	if task.Status != domain.NotificationTaskStatusRetryWait {
		t.Fatalf("expected status RETRY_WAIT, got %s", task.Status)
	}
	if task.RetryCount < 1 {
		t.Fatalf("expected retry count >= 1, got %d", task.RetryCount)
	}

	// Verify attempt logs exist
	attempts, listErr := repo.ListAttemptLogs(ctx, resp.TaskID)
	if listErr != nil {
		t.Fatalf("list attempts failed: %v", listErr)
	}
	if len(attempts) < 1 {
		t.Fatalf("expected at least 1 attempt, got %d", len(attempts))
	}

	t.Logf("task entered retry state with %d attempt(s), retry count: %d", len(attempts), task.RetryCount)
}

// TestIntegration_DeadLetterEscalation tests task escalation to dead letter after max retries
func TestIntegration_DeadLetterEscalation(t *testing.T) {
	// Setup
	repo := memory.NewNotificationTaskRepository()
	registry := adapter.NewRegistry(delivery.TimeoutConfig{})
	metricsSvc := metrics.New()
	logger := createTestLogger()

	intakeSvc := intake.NewService(repo, registry, metricsSvc)
	executor := worker.NewExecutor(repo, registry, delivery.NewHTTPClient(), metricsSvc)
	limiter := worker.NewVendorLimiter(config.OutboundConfig{
		DefaultConcurrency: 8,
	})
	workerSvc := worker.NewDeliveryWorker(logger, repo, executor, limiter, 4)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// Start worker in background
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = workerSvc.Run(ctx)
	}()

	// Create task with mock-fail (always fails with non-retryable error)
	req := intake.CreateNotificationRequest{
		VendorCode: "mock-fail",
		EventType:  "payment_failed",
		BizKey:     "biz-integration-dead-001",
		Payload: map[string]any{
			"paymentId": "pay-999",
		},
	}

	resp, created, err := intakeSvc.Create(ctx, req)
	if err != nil {
		t.Fatalf("intake create failed: %v", err)
	}
	if !created {
		t.Fatal("expected new task to be created")
	}

	t.Logf("created task for dead letter test: %s", resp.TaskID)

	// Wait for processing and failure
	time.Sleep(2 * time.Second)

	// Verify task entered FAILED or DEAD status
	task, getErr := repo.GetByTaskUUID(ctx, resp.TaskID)
	if getErr != nil {
		t.Fatalf("get task failed: %v", getErr)
	}

	if task.Status != domain.NotificationTaskStatusFailed && task.Status != domain.NotificationTaskStatusDead {
		t.Fatalf("expected status FAILED or DEAD, got %s", task.Status)
	}

	// Verify attempt logs exist
	attempts, listErr := repo.ListAttemptLogs(ctx, resp.TaskID)
	if listErr != nil {
		t.Fatalf("list attempts failed: %v", listErr)
	}
	if len(attempts) < 1 {
		t.Fatalf("expected at least 1 attempt, got %d", len(attempts))
	}

	t.Logf("task entered terminal state %s with %d attempt(s)", task.Status, len(attempts))
}

// TestIntegration_Idempotency tests that duplicate requests return same task ID
func TestIntegration_Idempotency(t *testing.T) {
	// Setup
	repo := memory.NewNotificationTaskRepository()
	registry := adapter.NewRegistry(delivery.TimeoutConfig{})
	metricsSvc := metrics.New()

	intakeSvc := intake.NewService(repo, registry, metricsSvc)

	ctx := context.Background()

	// Common request
	req := intake.CreateNotificationRequest{
		VendorCode: "mock-success",
		EventType:  "user_registered",
		BizKey:     "biz-integration-idempotent-001",
		Payload: map[string]any{
			"userId": 888,
		},
	}

	// First request
	resp1, created1, err1 := intakeSvc.Create(ctx, req)
	if err1 != nil {
		t.Fatalf("first create failed: %v", err1)
	}
	if !created1 {
		t.Fatal("expected first request to create new task")
	}

	// Second request (duplicate)
	resp2, created2, err2 := intakeSvc.Create(ctx, req)
	if err2 != nil {
		t.Fatalf("second create failed: %v", err2)
	}
	if created2 {
		t.Fatal("expected second request to be deduplicated")
	}

	// Verify same task ID returned
	if resp1.TaskID != resp2.TaskID {
		t.Fatalf("expected same task ID, got %s vs %s", resp1.TaskID, resp2.TaskID)
	}

	// Verify only one task exists
	task, err := repo.GetByTaskUUID(ctx, resp1.TaskID)
	if err != nil {
		t.Fatalf("get task failed: %v", err)
	}
	if task.BizKey != req.BizKey {
		t.Fatalf("task bizKey mismatch: %s vs %s", task.BizKey, req.BizKey)
	}

	t.Logf("idempotency verified: duplicate requests return same task ID %s", resp1.TaskID)
}

// TestIntegration_ConcurrentIntake tests high concurrent intake requests
func TestIntegration_ConcurrentIntake(t *testing.T) {
	// Setup
	repo := memory.NewNotificationTaskRepository()
	registry := adapter.NewRegistry(delivery.TimeoutConfig{})
	metricsSvc := metrics.New()
	logger := createTestLogger()

	intakeSvc := intake.NewService(repo, registry, metricsSvc)
	executor := worker.NewExecutor(repo, registry, delivery.NewHTTPClient(), metricsSvc)
	limiter := worker.NewVendorLimiter(config.OutboundConfig{
		DefaultConcurrency: 16,
	})
	workerSvc := worker.NewDeliveryWorker(logger, repo, executor, limiter, 8)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Start worker in background
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = workerSvc.Run(ctx)
	}()

	// Concurrent intake
	const numRequests = 50
	const numWorkers = 10
	var accepted int64
	var duplicates int64
	var mu sync.Mutex

	startTime := time.Now()
	var intakeWg sync.WaitGroup
	errCh := make(chan error, numRequests)

	for i := 0; i < numRequests; i++ {
		intakeWg.Add(1)
		go func(idx int) {
			defer intakeWg.Done()
			req := intake.CreateNotificationRequest{
				VendorCode: "mock-success",
				EventType:  "bulk_event",
				BizKey:     fmt.Sprintf("biz-bulk-%d", idx%30), // 30 unique keys
				Payload: map[string]any{
					"index": idx,
				},
			}
			_, created, err := intakeSvc.Create(ctx, req)
			if err != nil {
				errCh <- fmt.Errorf("request %d: %w", idx, err)
				return
			}
			mu.Lock()
			if created {
				accepted++
			} else {
				duplicates++
			}
			mu.Unlock()
		}(i)
	}

	intakeWg.Wait()
	close(errCh)

	// Check for errors
	for err := range errCh {
		t.Errorf("intake error: %v", err)
	}

	elapsed := time.Since(startTime)
	t.Logf("completed %d requests in %v (%.2f req/s)", numRequests, elapsed, float64(numRequests)/elapsed.Seconds())
	t.Logf("accepted: %d, duplicates: %d", accepted, duplicates)

	// Verify counts
	if accepted != 30 {
		t.Errorf("expected 30 accepted (unique bizKeys), got %d", accepted)
	}
	if duplicates != 20 {
		t.Errorf("expected 20 duplicates, got %d", duplicates)
	}

	// Wait for processing
	time.Sleep(3 * time.Second)

	// Count successful tasks
	successCount := 0
	for i := 0; i < 30; i++ {
		bizKey := fmt.Sprintf("biz-bulk-%d", i)
		tasks, _ := repo.ListTasksByFilter(ctx, domain.NotificationTaskQueryFilter{
			Statuses: []domain.NotificationTaskStatus{domain.NotificationTaskStatusSuccess},
		})
		for _, task := range tasks {
			if strings.Contains(task.BizKey, bizKey) {
				successCount++
			}
		}
	}

	t.Logf("processed tasks: %d", successCount)
}

// TestIntegration_OpsServiceReplay tests ops service replay functionality
func TestIntegration_OpsServiceReplay(t *testing.T) {
	// Setup
	repo := memory.NewNotificationTaskRepository()
	registry := adapter.NewRegistry(delivery.TimeoutConfig{})
	metricsSvc := metrics.New()
	logger := createTestLogger()

	intakeSvc := intake.NewService(repo, registry, metricsSvc)
	opsSvc := ops.NewService(repo, logger)
	executor := worker.NewExecutor(repo, registry, delivery.NewHTTPClient(), metricsSvc)
	limiter := worker.NewVendorLimiter(config.OutboundConfig{
		DefaultConcurrency: 8,
	})
	workerSvc := worker.NewDeliveryWorker(logger, repo, executor, limiter, 4)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Start worker in background
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = workerSvc.Run(ctx)
	}()

	// Create and fail a task
	req := intake.CreateNotificationRequest{
		VendorCode: "mock-fail",
		EventType:  "test_replay",
		BizKey:     "biz-replay-001",
		Payload:    map[string]any{"test": true},
	}

	resp, _, err := intakeSvc.Create(ctx, req)
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}

	// Wait for initial processing and task failure
	time.Sleep(2 * time.Second)

	// Verify task is in FAILED status before replay
	task, checkErr := repo.GetByTaskUUID(ctx, resp.TaskID)
	if checkErr != nil {
		t.Fatalf("get task failed: %v", checkErr)
	}
	if task.Status != domain.NotificationTaskStatusFailed && task.Status != domain.NotificationTaskStatusDead {
		t.Logf("task status is %s, waiting more...", task.Status)
		time.Sleep(2 * time.Second)
	}

	// Replay the failed task
	replayReq := ops.ReplayRequest{
		TaskID:         resp.TaskID,
		OperatorID:     "test-operator",
		OperatorSource: "integration-test",
		Reason:         "testing replay functionality",
	}

	replayResp, replayErr := opsSvc.Replay(ctx, replayReq)
	if replayErr != nil {
		t.Fatalf("replay failed: %v", replayErr)
	}
	if replayResp.TaskID != resp.TaskID {
		t.Fatalf("replay response task ID mismatch")
	}

	// Verify replay logs exist
	logs, appErr := opsSvc.ListReplayLogs(ctx, resp.TaskID)
	if appErr != nil {
		t.Fatalf("list replay logs failed: %v", appErr)
	}
	if len(logs) != 1 {
		t.Fatalf("expected 1 replay log, got %d", len(logs))
	}
	if logs[0].OperatorID != "test-operator" {
		t.Fatalf("unexpected operator ID: %s", logs[0].OperatorID)
	}
	if logs[0].ReplayReason != "testing replay functionality" {
		t.Fatalf("unexpected replay reason: %s", logs[0].ReplayReason)
	}

	t.Logf("replay verified: task %s replayed by %s", replayResp.TaskID, logs[0].OperatorID)
}

// TestIntegration_MetricsCollection tests that metrics are properly collected
func TestIntegration_MetricsCollection(t *testing.T) {
	// Setup
	repo := memory.NewNotificationTaskRepository()
	registry := adapter.NewRegistry(delivery.TimeoutConfig{})
	metricsSvc := metrics.New()
	logger := createTestLogger()

	intakeSvc := intake.NewService(repo, registry, metricsSvc)
	executor := worker.NewExecutor(repo, registry, delivery.NewHTTPClient(), metricsSvc)
	limiter := worker.NewVendorLimiter(config.OutboundConfig{
		DefaultConcurrency: 8,
	})
	workerSvc := worker.NewDeliveryWorker(logger, repo, executor, limiter, 4)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Start worker in background
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = workerSvc.Run(ctx)
	}()

	// Create multiple notifications
	vendors := []string{"mock-success", "mock-success", "mock-fail"}
	for i, vendor := range vendors {
		req := intake.CreateNotificationRequest{
			VendorCode: vendor,
			EventType:  "metrics_test",
			BizKey:     fmt.Sprintf("biz-metrics-%d", i),
			Payload:    map[string]any{"index": i},
		}
		_, _, err := intakeSvc.Create(ctx, req)
		if err != nil {
			t.Fatalf("create %d failed: %v", i, err)
		}
	}

	// Wait for processing
	time.Sleep(2 * time.Second)

	// Render and verify metrics
	output := metricsSvc.RenderPrometheus()

	// Check for expected metrics
	expectedMetrics := []string{
		"notification_intake_requests_total",
		"notification_accepted_total",
		"notification_delivery_success_total",
		"notification_delivery_failure_total",
	}

	for _, metric := range expectedMetrics {
		if !strings.Contains(output, metric) {
			t.Errorf("expected metric %s in output", metric)
		}
	}

	// Check for vendor-specific metrics
	if !strings.Contains(output, `vendor="mock-success"`) {
		t.Errorf("expected mock-success vendor metric")
	}

	t.Logf("metrics collection verified")
	t.Logf("metrics output:\n%s", output)
}
