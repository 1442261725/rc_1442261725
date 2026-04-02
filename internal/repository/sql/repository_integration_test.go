package sqlrepo

import (
	"context"
	"database/sql"
	"os"
	"testing"
	"time"

	_ "github.com/lib/pq"

	"rightcapital/internal/domain"
)

func TestRepositoryTerminalQueryAndReplayLogs(t *testing.T) {
	dsn := os.Getenv("TEST_POSTGRES_DSN")
	if dsn == "" {
		dsn = "host=localhost port=55432 user=postgres password=postgres dbname=notification_db sslmode=disable"
	}

	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		t.Skipf("postgres not reachable: %v", err)
	}

	repo := New(db)
	now := time.Now().UTC()
	failedTaskUUID := "ntf_sql_repo_failed_" + now.Format("150405")
	deadTaskUUID := "ntf_sql_repo_dead_" + now.Format("150405")
	cleanup := func() {
		_, _ = db.ExecContext(context.Background(), `DELETE FROM notification_replay_log WHERE task_id IN (SELECT id FROM notification_task WHERE task_uuid IN ($1, $2))`, failedTaskUUID, deadTaskUUID)
		_, _ = db.ExecContext(context.Background(), `DELETE FROM notification_attempt_log WHERE task_id IN (SELECT id FROM notification_task WHERE task_uuid IN ($1, $2))`, failedTaskUUID, deadTaskUUID)
		_, _ = db.ExecContext(context.Background(), `DELETE FROM notification_task WHERE task_uuid IN ($1, $2)`, failedTaskUUID, deadTaskUUID)
	}
	defer cleanup()

	failedTask, created, err := repo.Create(ctx, domain.CreateTaskInput{
		TaskUUID:      failedTaskUUID,
		BizKey:        "biz-sql-failed-" + now.Format("150405"),
		VendorCode:    "vendor-sql",
		EventType:     "event-sql-failed",
		RequestMethod: "POST",
		TargetURL:     "mock://fail",
		RequestBody:   map[string]any{"foo": "bar"},
		AcceptedAt:    now.Add(-30 * time.Minute),
	})
	if err != nil || !created {
		t.Fatalf("create failed task: created=%v err=%v", created, err)
	}
	if _, err := repo.MarkQueued(ctx, failedTask.TaskUUID, now.Add(-29*time.Minute)); err != nil {
		t.Fatalf("mark queued failed task: %v", err)
	}
	if _, err := repo.MarkProcessing(ctx, failedTask.TaskUUID, now.Add(-25*time.Minute)); err != nil {
		t.Fatalf("mark processing failed task: %v", err)
	}
	if _, err := repo.MarkFailed(ctx, failedTask.TaskUUID, "HTTP_4XX_NON_RETRYABLE", "failed", now.Add(-20*time.Minute)); err != nil {
		t.Fatalf("mark failed: %v", err)
	}
	if err := repo.AppendReplayLog(ctx, failedTask.TaskUUID, domain.NotificationReplayLog{OperatorID: "ops-1", OperatorSource: "console", ReplayReason: "manual fix", CreatedAt: now.Add(-19 * time.Minute)}); err != nil {
		t.Fatalf("append replay log failed task: %v", err)
	}

	deadTask, created, err := repo.Create(ctx, domain.CreateTaskInput{
		TaskUUID:      deadTaskUUID,
		BizKey:        "biz-sql-dead-" + now.Format("150405"),
		VendorCode:    "vendor-sql",
		EventType:     "event-sql-dead",
		RequestMethod: "POST",
		TargetURL:     "mock://fail",
		RequestBody:   map[string]any{"foo": "bar"},
		AcceptedAt:    now.Add(-40 * time.Minute),
	})
	if err != nil || !created {
		t.Fatalf("create dead task: created=%v err=%v", created, err)
	}
	if _, err := repo.MarkQueued(ctx, deadTask.TaskUUID, now.Add(-39*time.Minute)); err != nil {
		t.Fatalf("mark queued dead task: %v", err)
	}
	if _, err := repo.MarkProcessing(ctx, deadTask.TaskUUID, now.Add(-35*time.Minute)); err != nil {
		t.Fatalf("mark processing dead task: %v", err)
	}
	if _, err := repo.MarkDead(ctx, deadTask.TaskUUID, 6, "HTTP_5XX", "dead", now.Add(-30*time.Minute)); err != nil {
		t.Fatalf("mark dead: %v", err)
	}

	from := now.Add(-60 * time.Minute)
	to := now.Add(-10 * time.Minute)
	tasks, err := repo.ListTasksByFilter(ctx, domain.NotificationTaskQueryFilter{
		VendorCode: "vendor-sql",
		Statuses:   []domain.NotificationTaskStatus{domain.NotificationTaskStatusFailed, domain.NotificationTaskStatusDead},
		From:       &from,
		To:         &to,
	})
	if err != nil {
		t.Fatalf("list tasks: %v", err)
	}
	if len(tasks) != 2 {
		t.Fatalf("expected 2 tasks, got %d", len(tasks))
	}
	if tasks[0].TaskUUID != failedTaskUUID || tasks[1].TaskUUID != deadTaskUUID {
		t.Fatalf("unexpected tasks order: %+v", tasks)
	}

	logs, err := repo.ListReplayLogs(ctx, failedTaskUUID)
	if err != nil {
		t.Fatalf("list replay logs: %v", err)
	}
	if len(logs) != 1 || logs[0].OperatorID != "ops-1" {
		t.Fatalf("unexpected replay logs: %+v", logs)
	}
}

func TestRepositoryMarkReplayQueuedAllowsFailedAndDead(t *testing.T) {
	dsn := os.Getenv("TEST_POSTGRES_DSN")
	if dsn == "" {
		dsn = "host=localhost port=55432 user=postgres password=postgres dbname=notification_db sslmode=disable"
	}

	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		t.Skipf("postgres not reachable: %v", err)
	}

	repo := New(db)
	now := time.Now().UTC()
	failedTaskUUID := "ntf_sql_replay_failed_" + now.Format("150405")
	deadTaskUUID := "ntf_sql_replay_dead_" + now.Format("150405")
	cleanup := func() {
		_, _ = db.ExecContext(context.Background(), `DELETE FROM notification_attempt_log WHERE task_id IN (SELECT id FROM notification_task WHERE task_uuid IN ($1, $2))`, failedTaskUUID, deadTaskUUID)
		_, _ = db.ExecContext(context.Background(), `DELETE FROM notification_replay_log WHERE task_id IN (SELECT id FROM notification_task WHERE task_uuid IN ($1, $2))`, failedTaskUUID, deadTaskUUID)
		_, _ = db.ExecContext(context.Background(), `DELETE FROM notification_task WHERE task_uuid IN ($1, $2)`, failedTaskUUID, deadTaskUUID)
	}
	defer cleanup()

	failedTask, created, err := repo.Create(ctx, domain.CreateTaskInput{
		TaskUUID:      failedTaskUUID,
		BizKey:        "biz-sql-replay-failed-" + now.Format("150405"),
		VendorCode:    "vendor-sql-replay",
		EventType:     "event-sql-replay-failed",
		RequestMethod: "POST",
		TargetURL:     "mock://fail",
		RequestBody:   map[string]any{"foo": "bar"},
		AcceptedAt:    now,
	})
	if err != nil || !created {
		t.Fatalf("create failed replay task: created=%v err=%v", created, err)
	}
	if _, err := repo.MarkQueued(ctx, failedTask.TaskUUID, now.Add(time.Second)); err != nil {
		t.Fatalf("mark queued failed replay task: %v", err)
	}
	if _, err := repo.MarkProcessing(ctx, failedTask.TaskUUID, now.Add(2*time.Second)); err != nil {
		t.Fatalf("mark processing failed replay task: %v", err)
	}
	if _, err := repo.MarkFailed(ctx, failedTask.TaskUUID, "HTTP_4XX_NON_RETRYABLE", "failed", now.Add(3*time.Second)); err != nil {
		t.Fatalf("mark failed replay task: %v", err)
	}

	deadTask, created, err := repo.Create(ctx, domain.CreateTaskInput{
		TaskUUID:      deadTaskUUID,
		BizKey:        "biz-sql-replay-dead-" + now.Format("150405"),
		VendorCode:    "vendor-sql-replay",
		EventType:     "event-sql-replay-dead",
		RequestMethod: "POST",
		TargetURL:     "mock://fail",
		RequestBody:   map[string]any{"foo": "bar"},
		AcceptedAt:    now,
	})
	if err != nil || !created {
		t.Fatalf("create dead replay task: created=%v err=%v", created, err)
	}
	if _, err := repo.MarkQueued(ctx, deadTask.TaskUUID, now.Add(time.Second)); err != nil {
		t.Fatalf("mark queued dead replay task: %v", err)
	}
	if _, err := repo.MarkProcessing(ctx, deadTask.TaskUUID, now.Add(2*time.Second)); err != nil {
		t.Fatalf("mark processing dead replay task: %v", err)
	}
	if _, err := repo.MarkDead(ctx, deadTask.TaskUUID, 6, "HTTP_5XX", "dead", now.Add(3*time.Second)); err != nil {
		t.Fatalf("mark dead replay task: %v", err)
	}

	queuedFailed, err := repo.MarkReplayQueued(ctx, failedTask.TaskUUID, now.Add(4*time.Second))
	if err != nil {
		t.Fatalf("mark replay queued failed task: %v", err)
	}
	if queuedFailed.Status != domain.NotificationTaskStatusQueued {
		t.Fatalf("expected failed replay task queued, got %s", queuedFailed.Status)
	}

	queuedDead, err := repo.MarkReplayQueued(ctx, deadTask.TaskUUID, now.Add(4*time.Second))
	if err != nil {
		t.Fatalf("mark replay queued dead task: %v", err)
	}
	if queuedDead.Status != domain.NotificationTaskStatusQueued {
		t.Fatalf("expected dead replay task queued, got %s", queuedDead.Status)
	}
}