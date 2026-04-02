package memory

import (
	"context"
	"testing"
	"time"

	"rightcapital/internal/domain"
)

func TestListTasksByFilterReturnsFailedAndDeadTasks(t *testing.T) {
	t.Parallel()

	repo := NewNotificationTaskRepository()
	base := time.Now().UTC().Add(-2 * time.Hour)

	taskFailed, created, err := repo.Create(context.Background(), domain.CreateTaskInput{
		TaskUUID:      "ntf_failed",
		BizKey:        "biz-failed",
		VendorCode:    "vendor-a",
		EventType:     "event-a",
		RequestMethod: "POST",
		TargetURL:     "mock://fail",
		RequestBody:   map[string]any{"foo": "bar"},
		AcceptedAt:    base,
	})
	if err != nil || !created {
		t.Fatalf("create failed task: created=%v err=%v", created, err)
	}
	if _, err := repo.MarkFailed(context.Background(), taskFailed.TaskUUID, "HTTP_4XX_NON_RETRYABLE", "failed", base.Add(30*time.Minute)); err != nil {
		t.Fatalf("mark failed: %v", err)
	}

	taskDead, created, err := repo.Create(context.Background(), domain.CreateTaskInput{
		TaskUUID:      "ntf_dead",
		BizKey:        "biz-dead",
		VendorCode:    "vendor-a",
		EventType:     "event-b",
		RequestMethod: "POST",
		TargetURL:     "mock://fail",
		RequestBody:   map[string]any{"foo": "bar"},
		AcceptedAt:    base,
	})
	if err != nil || !created {
		t.Fatalf("create dead task: created=%v err=%v", created, err)
	}
	if _, err := repo.MarkDead(context.Background(), taskDead.TaskUUID, 6, "HTTP_5XX", "dead", base.Add(45*time.Minute)); err != nil {
		t.Fatalf("mark dead: %v", err)
	}

	_, created, err = repo.Create(context.Background(), domain.CreateTaskInput{
		TaskUUID:      "ntf_success",
		BizKey:        "biz-success",
		VendorCode:    "vendor-a",
		EventType:     "event-c",
		RequestMethod: "POST",
		TargetURL:     "mock://success",
		RequestBody:   map[string]any{"foo": "bar"},
		AcceptedAt:    base,
	})
	if err != nil || !created {
		t.Fatalf("create success task: created=%v err=%v", created, err)
	}

	from := base.Add(20 * time.Minute)
	to := base.Add(1 * time.Hour)
	tasks, err := repo.ListTasksByFilter(context.Background(), domain.NotificationTaskQueryFilter{
		VendorCode: "vendor-a",
		From:       &from,
		To:         &to,
	})
	if err != nil {
		t.Fatalf("list tasks by filter: %v", err)
	}
	if len(tasks) != 2 {
		t.Fatalf("expected 2 terminal tasks, got %d", len(tasks))
	}
	if tasks[0].TaskUUID != taskDead.TaskUUID || tasks[1].TaskUUID != taskFailed.TaskUUID {
		t.Fatalf("unexpected order: got %s then %s", tasks[0].TaskUUID, tasks[1].TaskUUID)
	}
}

func TestReplayLogsArePersisted(t *testing.T) {
	t.Parallel()

	repo := NewNotificationTaskRepository()
	task, created, err := repo.Create(context.Background(), domain.CreateTaskInput{
		TaskUUID:      "ntf_replay",
		BizKey:        "biz-replay",
		VendorCode:    "vendor-replay",
		EventType:     "event-replay",
		RequestMethod: "POST",
		TargetURL:     "mock://fail",
		RequestBody:   map[string]any{"foo": "bar"},
		AcceptedAt:    time.Now().UTC(),
	})
	if err != nil || !created {
		t.Fatalf("create task: created=%v err=%v", created, err)
	}

	if err := repo.AppendReplayLog(context.Background(), task.TaskUUID, domain.NotificationReplayLog{OperatorID: "ops-1", OperatorSource: "console", ReplayReason: "manual fix", CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatalf("append replay log: %v", err)
	}

	logs, err := repo.ListReplayLogs(context.Background(), task.TaskUUID)
	if err != nil {
		t.Fatalf("list replay logs: %v", err)
	}
	if len(logs) != 1 {
		t.Fatalf("expected 1 replay log, got %d", len(logs))
	}
	if logs[0].OperatorID != "ops-1" || logs[0].ReplayReason != "manual fix" {
		t.Fatalf("unexpected replay log: %+v", logs[0])
	}
}
