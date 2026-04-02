package sqlrepo

import (
	"context"
	"database/sql"
	"os"
	"sync"
	"testing"
	"time"

	_ "github.com/lib/pq"

	"rightcapital/internal/domain"
	"rightcapital/internal/repository"
)

// getTestDB returns a test database connection.
// Uses TEST_POSTGRES_DSN env var or defaults to docker-compose setup.
func getTestDB(t *testing.T) (*sql.DB, func()) {
	dsn := os.Getenv("TEST_POSTGRES_DSN")
	if dsn == "" {
		dsn = "host=localhost port=55432 user=postgres password=postgres dbname=notification_db sslmode=disable"
	}

	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}

	cleanup := func() {
		_ = db.Close()
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		t.Skipf("postgres not reachable: %v", err)
	}

	return db, cleanup
}

// cleanupTask removes test tasks from database.
func cleanupTask(t *testing.T, db *sql.DB, uuids ...string) {
	for _, uuid := range uuids {
		_, _ = db.ExecContext(context.Background(), `DELETE FROM notification_replay_log WHERE task_id IN (SELECT id FROM notification_task WHERE task_uuid = $1)`, uuid)
		_, _ = db.ExecContext(context.Background(), `DELETE FROM notification_attempt_log WHERE task_id IN (SELECT id FROM notification_task WHERE task_uuid = $1)`, uuid)
		_, _ = db.ExecContext(context.Background(), `DELETE FROM notification_task WHERE task_uuid = $1`, uuid)
	}
}

// TestRepositoryCreateAndGet tests basic CRUD operations.
func TestRepositoryCreateAndGet(t *testing.T) {
	db, cleanup := getTestDB(t)
	defer cleanup()

	repo := New(db)
	ctx := context.Background()
	now := time.Now().UTC()
	taskUUID := "ntf_crud_" + now.Format("150405")

	defer cleanupTask(t, db, taskUUID)

	// Create
	input := domain.CreateTaskInput{
		TaskUUID:      taskUUID,
		BizKey:        "biz-crud-" + now.Format("150405"),
		VendorCode:    "vendor-crud",
		EventType:     "event-crud",
		RequestMethod: "POST",
		TargetURL:     "https://example.com/api",
		RequestBody:   map[string]any{"userId": 123, "action": "create"},
		RequestHeaders: map[string]string{"X-Custom-Header": "test"},
		AcceptedAt:    now,
	}

	task, created, err := repo.Create(ctx, input)
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	if !created {
		t.Fatalf("expected new task")
	}
	if task.TaskUUID != taskUUID {
		t.Fatalf("unexpected task uuid: %s", task.TaskUUID)
	}
	if task.Status != domain.NotificationTaskStatusAccepted {
		t.Fatalf("expected ACCEPTED status, got %s", task.Status)
	}

	// Get by TaskUUID
	retrieved, err := repo.GetByTaskUUID(ctx, taskUUID)
	if err != nil {
		t.Fatalf("get by uuid: %v", err)
	}
	if retrieved.BizKey != input.BizKey {
		t.Fatalf("bizKey mismatch: %s != %s", retrieved.BizKey, input.BizKey)
	}

	// Get by BusinessKey
	byBizKey, err := repo.GetByBusinessKey(ctx, input.BizKey, input.VendorCode, input.EventType)
	if err != nil {
		t.Fatalf("get by biz key: %v", err)
	}
	if byBizKey.TaskUUID != taskUUID {
		t.Fatalf("taskUUID mismatch: %s != %s", byBizKey.TaskUUID, taskUUID)
	}
}

// TestRepositoryIdempotency tests that duplicate creates return existing task.
func TestRepositoryIdempotency(t *testing.T) {
	db, cleanup := getTestDB(t)
	defer cleanup()

	repo := New(db)
	ctx := context.Background()
	now := time.Now().UTC()
	taskUUID := "ntf_idemp_" + now.Format("150405")

	defer cleanupTask(t, db, taskUUID)

	input := domain.CreateTaskInput{
		TaskUUID:   taskUUID,
		BizKey:     "biz-idemp-" + now.Format("150405"),
		VendorCode: "vendor-idemp",
		EventType:  "event-idemp",
		RequestBody: map[string]any{"data": "test"},
		AcceptedAt: now,
	}

	// First create
	task1, created1, err1 := repo.Create(ctx, input)
	if err1 != nil {
		t.Fatalf("first create: %v", err1)
	}
	if !created1 {
		t.Fatalf("expected first create to be new")
	}

	// Second create (duplicate)
	task2, created2, err2 := repo.Create(ctx, input)
	if err2 != nil {
		t.Fatalf("second create: %v", err2)
	}
	if created2 {
		t.Fatalf("expected second create to be duplicate")
	}
	if task2.TaskUUID != task1.TaskUUID {
		t.Fatalf("duplicate should return same task")
	}
}

// TestRepositoryStateTransitions tests valid state transitions.
func TestRepositoryStateTransitions(t *testing.T) {
	db, cleanup := getTestDB(t)
	defer cleanup()

	repo := New(db)
	ctx := context.Background()
	now := time.Now().UTC()
	taskUUID := "ntf_state_" + now.Format("150405")

	defer cleanupTask(t, db, taskUUID)

	// Create
	_, _, _ = repo.Create(ctx, domain.CreateTaskInput{
		TaskUUID:   taskUUID,
		BizKey:     "biz-state-" + now.Format("150405"),
		VendorCode: "vendor-state",
		EventType:  "event-state",
		RequestBody: map[string]any{"test": true},
		AcceptedAt: now,
	})

	// ACCEPTED -> QUEUED
	queued, err := repo.MarkQueued(ctx, taskUUID, now.Add(time.Second))
	if err != nil {
		t.Fatalf("mark queued: %v", err)
	}
	if queued.Status != domain.NotificationTaskStatusQueued {
		t.Fatalf("expected QUEUED, got %s", queued.Status)
	}

	// QUEUED -> PROCESSING
	processing, err := repo.MarkProcessing(ctx, taskUUID, now.Add(2*time.Second))
	if err != nil {
		t.Fatalf("mark processing: %v", err)
	}
	if processing.Status != domain.NotificationTaskStatusProcessing {
		t.Fatalf("expected PROCESSING, got %s", processing.Status)
	}

	// PROCESSING -> SUCCESS
	success, err := repo.MarkSuccess(ctx, taskUUID, intPtr(200), "OK", now.Add(3*time.Second))
	if err != nil {
		t.Fatalf("mark success: %v", err)
	}
	if success.Status != domain.NotificationTaskStatusSuccess {
		t.Fatalf("expected SUCCESS, got %s", success.Status)
	}
}

// TestRepositoryRetryStateTransitions tests retry-related state transitions.
func TestRepositoryRetryStateTransitions(t *testing.T) {
	db, cleanup := getTestDB(t)
	defer cleanup()

	repo := New(db)
	ctx := context.Background()
	now := time.Now().UTC()
	taskUUID := "ntf_retry_" + now.Format("150405")

	defer cleanupTask(t, db, taskUUID)

	// Create and queue
	_, _, _ = repo.Create(ctx, domain.CreateTaskInput{
		TaskUUID:   taskUUID,
		BizKey:     "biz-retry-" + now.Format("150405"),
		VendorCode: "vendor-retry",
		EventType:  "event-retry",
		RequestBody: map[string]any{"test": true},
		AcceptedAt: now,
	})
	repo.MarkQueued(ctx, taskUUID, now.Add(time.Second))
	repo.MarkProcessing(ctx, taskUUID, now.Add(2*time.Second))

	// PROCESSING -> RETRY_WAIT (retry 1)
	retry1, err := repo.MarkRetryWait(ctx, taskUUID, 1, now.Add(5*time.Minute), "HTTP_503", "service unavailable", now.Add(3*time.Second))
	if err != nil {
		t.Fatalf("mark retry wait: %v", err)
	}
	if retry1.Status != domain.NotificationTaskStatusRetryWait {
		t.Fatalf("expected RETRY_WAIT, got %s", retry1.Status)
	}
	if retry1.RetryCount != 1 {
		t.Fatalf("expected retry count 1, got %d", retry1.RetryCount)
	}

	// RETRY_WAIT -> QUEUED (scanner requeues)
	repo.MarkReplayQueued(ctx, taskUUID, now.Add(6*time.Minute))

	// Queue -> Processing again
	repo.MarkProcessing(ctx, taskUUID, now.Add(7*time.Second))

	// PROCESSING -> RETRY_WAIT (retry 2)
	retry2, err := repo.MarkRetryWait(ctx, taskUUID, 2, now.Add(15*time.Minute), "HTTP_503", "still unavailable", now.Add(8*time.Second))
	if err != nil {
		t.Fatalf("mark retry wait 2: %v", err)
	}
	if retry2.RetryCount != 2 {
		t.Fatalf("expected retry count 2, got %d", retry2.RetryCount)
	}
}

// TestRepositoryAttemptLogs tests attempt log persistence.
func TestRepositoryAttemptLogs(t *testing.T) {
	db, cleanup := getTestDB(t)
	defer cleanup()

	repo := New(db)
	ctx := context.Background()
	now := time.Now().UTC()
	taskUUID := "ntf_attempt_" + now.Format("150405")

	defer cleanupTask(t, db, taskUUID)

	// Create task
	task, _, _ := repo.Create(ctx, domain.CreateTaskInput{
		TaskUUID:   taskUUID,
		BizKey:     "biz-attempt-" + now.Format("150405"),
		VendorCode: "vendor-attempt",
		EventType:  "event-attempt",
		RequestBody: map[string]any{"test": true},
		AcceptedAt: now,
	})

	// Append attempt logs
	attempt1 := domain.NotificationAttemptLog{
		TaskID:     task.ID,
		AttemptNo:  1,
		VendorCode: "vendor-attempt",
		RequestMethod: "POST",
		RequestURL: "https://api.example.com/notify",
		RequestHeaders: map[string]string{"Content-Type": "application/json"},
		ResponseCode: intPtr(503),
		ResultType: domain.NotificationDeliveryResultTypeRetryableFailure,
		ErrorCode: "HTTP_503",
		ErrorMessage: "service unavailable",
		StartedAt: now.Add(time.Second),
		FinishedAt: now.Add(2 * time.Second),
		DurationMS: 1500,
		CreatedAt: now.Add(2 * time.Second),
	}
	if err := repo.AppendAttemptLog(ctx, taskUUID, attempt1); err != nil {
		t.Fatalf("append attempt 1: %v", err)
	}

	attempt2 := domain.NotificationAttemptLog{
		TaskID:     task.ID,
		AttemptNo:  2,
		VendorCode: "vendor-attempt",
		RequestMethod: "POST",
		RequestURL: "https://api.example.com/notify",
		ResponseCode: intPtr(200),
		ResultType: domain.NotificationDeliveryResultTypeSuccess,
		StartedAt: now.Add(5 * time.Minute),
		FinishedAt: now.Add(5*time.Minute + 500*time.Millisecond),
		DurationMS: 500,
		CreatedAt: now.Add(5*time.Minute + 500*time.Millisecond),
	}
	if err := repo.AppendAttemptLog(ctx, taskUUID, attempt2); err != nil {
		t.Fatalf("append attempt 2: %v", err)
	}

	// List attempts
	attempts, err := repo.ListAttemptLogs(ctx, taskUUID)
	if err != nil {
		t.Fatalf("list attempts: %v", err)
	}
	if len(attempts) != 2 {
		t.Fatalf("expected 2 attempts, got %d", len(attempts))
	}
	if attempts[0].AttemptNo != 1 {
		t.Fatalf("first attempt should be #1")
	}
	if attempts[1].AttemptNo != 2 {
		t.Fatalf("second attempt should be #2")
	}
}

// TestRepositoryDeadLetter tests dead letter state transition.
func TestRepositoryDeadLetter(t *testing.T) {
	db, cleanup := getTestDB(t)
	defer cleanup()

	repo := New(db)
	ctx := context.Background()
	now := time.Now().UTC()
	taskUUID := "ntf_dead_" + now.Format("150405")

	defer cleanupTask(t, db, taskUUID)

	// Create and process
	_, _, _ = repo.Create(ctx, domain.CreateTaskInput{
		TaskUUID:   taskUUID,
		BizKey:     "biz-dead-" + now.Format("150405"),
		VendorCode: "vendor-dead",
		EventType:  "event-dead",
		RequestBody: map[string]any{"test": true},
		AcceptedAt: now,
	})
	repo.MarkQueued(ctx, taskUUID, now.Add(time.Second))
	repo.MarkProcessing(ctx, taskUUID, now.Add(2*time.Second))

	// Mark as DEAD (exceeded max retries)
	dead, err := repo.MarkDead(ctx, taskUUID, 6, "HTTP_5XX", "max retries exceeded", now.Add(30*time.Minute))
	if err != nil {
		t.Fatalf("mark dead: %v", err)
	}
	if dead.Status != domain.NotificationTaskStatusDead {
		t.Fatalf("expected DEAD, got %s", dead.Status)
	}
	if dead.RetryCount != 6 {
		t.Fatalf("expected retry count 6, got %d", dead.RetryCount)
	}

	// DEAD -> QUEUED (manual replay)
	replayed, err := repo.MarkReplayQueued(ctx, taskUUID, now.Add(31*time.Minute))
	if err != nil {
		t.Fatalf("replay dead: %v", err)
	}
	if replayed.Status != domain.NotificationTaskStatusQueued {
		t.Fatalf("expected QUEUED after replay, got %s", replayed.Status)
	}
}

// TestRepositoryListFiltering tests task list filtering.
func TestRepositoryListFiltering(t *testing.T) {
	db, cleanup := getTestDB(t)
	defer cleanup()

	repo := New(db)
	ctx := context.Background()
	now := time.Now().UTC()

	taskUUID1 := "ntf_list_1_" + now.Format("150405")
	taskUUID2 := "ntf_list_2_" + now.Format("150405")

	defer cleanupTask(t, db, taskUUID1, taskUUID2)

	// Create two tasks with different vendors
	_, _, _ = repo.Create(ctx, domain.CreateTaskInput{
		TaskUUID:   taskUUID1,
		BizKey:     "biz-list-1",
		VendorCode: "vendor-a",
		EventType:  "event-a",
		RequestBody: map[string]any{"test": true},
		AcceptedAt: now,
	})
	_, _, _ = repo.Create(ctx, domain.CreateTaskInput{
		TaskUUID:   taskUUID2,
		BizKey:     "biz-list-2",
		VendorCode: "vendor-b",
		EventType:  "event-b",
		RequestBody: map[string]any{"test": true},
		AcceptedAt: now,
	})

	// Set different statuses
	repo.MarkQueued(ctx, taskUUID1, now.Add(time.Second))
	repo.MarkProcessing(ctx, taskUUID1, now.Add(2*time.Second))
	repo.MarkSuccess(ctx, taskUUID1, intPtr(200), "OK", now.Add(3*time.Second))

	repo.MarkQueued(ctx, taskUUID2, now.Add(time.Second))
	repo.MarkProcessing(ctx, taskUUID2, now.Add(2*time.Second))
	repo.MarkFailed(ctx, taskUUID2, "HTTP_500", "internal error", now.Add(3*time.Second))

	// Filter by vendor
	tasks, err := repo.ListTasksByFilter(ctx, domain.NotificationTaskQueryFilter{
		VendorCode: "vendor-a",
		Limit: 10,
	})
	if err != nil {
		t.Fatalf("list by vendor: %v", err)
	}
	if len(tasks) != 1 {
		t.Fatalf("expected 1 task for vendor-a, got %d", len(tasks))
	}

	// Filter by status
	failedTasks, err := repo.ListTasksByFilter(ctx, domain.NotificationTaskQueryFilter{
		Statuses: []domain.NotificationTaskStatus{domain.NotificationTaskStatusFailed},
		Limit: 10,
	})
	if err != nil {
		t.Fatalf("list failed: %v", err)
	}
	if len(failedTasks) != 1 {
		t.Fatalf("expected 1 failed task, got %d", len(failedTasks))
	}
}

// TestRepositoryConcurrency tests concurrent task operations.
func TestRepositoryConcurrency(t *testing.T) {
	db, cleanup := getTestDB(t)
	defer cleanup()

	repo := New(db)
	ctx := context.Background()
	now := time.Now().UTC()

	const numTasks = 20
	taskUUIDs := make([]string, numTasks)
	for i := 0; i < numTasks; i++ {
		taskUUIDs[i] = "ntf_concurrent_" + now.Format("150405") + "_" + string(rune('A'+i))
	}

	defer func() {
		for _, uuid := range taskUUIDs {
			cleanupTask(t, db, uuid)
		}
	}()

	// Concurrent creates
	var wg sync.WaitGroup
	errCh := make(chan error, numTasks)

	for i := 0; i < numTasks; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, _, err := repo.Create(ctx, domain.CreateTaskInput{
				TaskUUID:   taskUUIDs[idx],
				BizKey:     "biz-concurrent-" + string(rune('A'+idx)),
				VendorCode: "vendor-concurrent",
				EventType:  "event-concurrent",
				RequestBody: map[string]any{"index": idx},
				AcceptedAt: now,
			})
			if err != nil {
				errCh <- err
			}
		}(i)
	}

	wg.Wait()
	close(errCh)

	for err := range errCh {
		t.Fatalf("concurrent create: %v", err)
	}

	// Verify all tasks created
	allTasks, err := repo.ListTasksByFilter(ctx, domain.NotificationTaskQueryFilter{
		Limit: 50,
	})
	if err != nil {
		t.Fatalf("list all: %v", err)
	}
	if len(allTasks) < numTasks {
		t.Fatalf("expected at least %d tasks, got %d", numTasks, len(allTasks))
	}
}

// TestRepositoryNotFound tests that non-existent tasks return ErrTaskNotFound.
func TestRepositoryNotFound(t *testing.T) {
	db, cleanup := getTestDB(t)
	defer cleanup()

	repo := New(db)
	ctx := context.Background()

	_, err := repo.GetByTaskUUID(ctx, "non-existent-uuid")
	if err != repository.ErrTaskNotFound {
		t.Fatalf("expected ErrTaskNotFound, got %v", err)
	}

	_, err = repo.GetByBusinessKey(ctx, "non-existent-biz", "vendor", "event")
	if err != repository.ErrTaskNotFound {
		t.Fatalf("expected ErrTaskNotFound for biz key, got %v", err)
	}
}

// TestRepositoryReplayLogPersistence tests replay log audit trail.
func TestRepositoryReplayLogPersistence(t *testing.T) {
	db, cleanup := getTestDB(t)
	defer cleanup()

	repo := New(db)
	ctx := context.Background()
	now := time.Now().UTC()
	taskUUID := "ntf_replay_log_" + now.Format("150405")

	defer cleanupTask(t, db, taskUUID)

	// Create and fail task
	task, _, _ := repo.Create(ctx, domain.CreateTaskInput{
		TaskUUID:   taskUUID,
		BizKey:     "biz-replay-log-" + now.Format("150405"),
		VendorCode: "vendor-replay-log",
		EventType:  "event-replay-log",
		RequestBody: map[string]any{"test": true},
		AcceptedAt: now,
	})
	repo.MarkQueued(ctx, taskUUID, now.Add(time.Second))
	repo.MarkProcessing(ctx, taskUUID, now.Add(2*time.Second))
	repo.MarkFailed(ctx, taskUUID, "HTTP_500", "error", now.Add(3*time.Second))

	// Multiple replay operations
	repo.MarkReplayQueued(ctx, taskUUID, now.Add(4*time.Second))
	repo.MarkProcessing(ctx, taskUUID, now.Add(5*time.Second))
	repo.MarkFailed(ctx, taskUUID, "HTTP_500", "error again", now.Add(6*time.Second))

	repo.MarkReplayQueued(ctx, taskUUID, now.Add(7*time.Second))

	// Append replay logs manually (simulating what ops service does)
	_ = repo.AppendReplayLog(ctx, taskUUID, domain.NotificationReplayLog{
		TaskID: task.ID,
		OperatorID: "ops-user-1",
		OperatorSource: "admin-console",
		ReplayReason: "first retry",
		CreatedAt: now.Add(4 * time.Second),
	})
	_ = repo.AppendReplayLog(ctx, taskUUID, domain.NotificationReplayLog{
		TaskID: task.ID,
		OperatorID: "ops-user-2",
		OperatorSource: "api",
		ReplayReason: "second retry",
		CreatedAt: now.Add(7 * time.Second),
	})

	// List replay logs
	logs, err := repo.ListReplayLogs(ctx, taskUUID)
	if err != nil {
		t.Fatalf("list replay logs: %v", err)
	}
	if len(logs) != 2 {
		t.Fatalf("expected 2 replay logs, got %d", len(logs))
	}
	if logs[0].OperatorID != "ops-user-2" {
		t.Fatalf("expected most recent first, got %s", logs[0].OperatorID)
	}
}

func intPtr(v int) *int {
	return &v
}
