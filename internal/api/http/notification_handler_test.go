package http

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"rightcapital/internal/adapter"
	"rightcapital/internal/common"
	"rightcapital/internal/delivery"
	"rightcapital/internal/domain"
	obsmetrics "rightcapital/internal/observability/metrics"
	"rightcapital/internal/repository/memory"
	"rightcapital/internal/service/intake"
	"rightcapital/internal/service/ops"

	"go.uber.org/zap"
)

type testEnvelope struct {
	Code    string          `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

type testCreateData struct {
	TaskID string                        `json:"taskId"`
	BizKey string                        `json:"bizKey"`
	Status domain.NotificationTaskStatus `json:"status"`
}

type testTaskData struct {
	TaskID     string                        `json:"taskId"`
	BizKey     string                        `json:"bizKey"`
	VendorCode string                        `json:"vendorCode"`
	EventType  string                        `json:"eventType"`
	Status     domain.NotificationTaskStatus `json:"status"`
}

type testReplayData struct {
	TaskID string                        `json:"taskId"`
	Status domain.NotificationTaskStatus `json:"status"`
}

type testReplayLogData struct {
	OperatorID     string `json:"operatorId"`
	OperatorSource string `json:"operatorSource"`
	ReplayReason   string `json:"replayReason"`
}

func TestNotificationHandlerCreateQueryAttemptsAndReplay(t *testing.T) {
	repo := memory.NewNotificationTaskRepository()
	log, _ := zap.NewProduction()
	registry := adapter.NewRegistry(delivery.TimeoutConfig{})
	metricsSvc := obsmetrics.New()
	intakeSvc := intake.NewService(repo, registry, metricsSvc)
	opsSvc := ops.NewService(repo, log)
	handler := NewNotificationHandler(intakeSvc, opsSvc, log)

	createReq := httptest.NewRequest(http.MethodPost, "/api/v1/notifications", bytes.NewBufferString(`{"vendorCode":"mock-success","eventType":"subscription_paid","bizKey":"biz-handler-1","payload":{"userId":123}}`))
	createRec := httptest.NewRecorder()
	handler.CreateNotification(createRec, createReq)
	if createRec.Code != http.StatusAccepted {
		t.Fatalf("unexpected create status: %d body=%s", createRec.Code, createRec.Body.String())
	}

	var createEnv testEnvelope
	if err := json.Unmarshal(createRec.Body.Bytes(), &createEnv); err != nil {
		t.Fatalf("decode create response: %v", err)
	}
	if createEnv.Code != string(common.CodeAccepted) {
		t.Fatalf("unexpected create code: %s body=%s", createEnv.Code, createRec.Body.String())
	}

	var createData testCreateData
	if err := json.Unmarshal(createEnv.Data, &createData); err != nil {
		t.Fatalf("decode create data: %v", err)
	}
	if createData.TaskID == "" || createData.Status != domain.NotificationTaskStatusQueued {
		t.Fatalf("unexpected create data: %+v", createData)
	}

	getReq := httptest.NewRequest(http.MethodGet, "/api/v1/notifications/"+createData.TaskID, nil)
	getRec := httptest.NewRecorder()
	handler.GetNotification(getRec, getReq)
	if getRec.Code != http.StatusOK {
		t.Fatalf("unexpected get status: %d body=%s", getRec.Code, getRec.Body.String())
	}

	var getEnv testEnvelope
	if err := json.Unmarshal(getRec.Body.Bytes(), &getEnv); err != nil {
		t.Fatalf("decode get response: %v", err)
	}
	var taskData testTaskData
	if err := json.Unmarshal(getEnv.Data, &taskData); err != nil {
		t.Fatalf("decode task data: %v", err)
	}
	if taskData.TaskID != createData.TaskID || taskData.Status != domain.NotificationTaskStatusQueued {
		t.Fatalf("unexpected task data: %+v", taskData)
	}

	attemptsReq := httptest.NewRequest(http.MethodGet, "/api/v1/notifications/"+createData.TaskID+"/attempts", nil)
	attemptsRec := httptest.NewRecorder()
	handler.ListAttempts(attemptsRec, attemptsReq)
	if attemptsRec.Code != http.StatusOK {
		t.Fatalf("unexpected attempts status: %d body=%s", attemptsRec.Code, attemptsRec.Body.String())
	}
	if !strings.Contains(attemptsRec.Body.String(), "[]") {
		t.Fatalf("expected empty attempts list, got %s", attemptsRec.Body.String())
	}

	if _, err := repo.MarkFailed(context.Background(), createData.TaskID, "HTTP_4XX_NON_RETRYABLE", "failed", time.Now().UTC()); err != nil {
		t.Fatalf("mark task failed: %v", err)
	}

	replayReq := httptest.NewRequest(http.MethodPost, "/api/v1/notifications/"+createData.TaskID+"/replay", bytes.NewBufferString(`{"operatorId":"ops-1","operatorSource":"admin-console","reason":"credentials fixed"}`))
	replayRec := httptest.NewRecorder()
	handler.ReplayNotification(replayRec, replayReq)
	if replayRec.Code != http.StatusAccepted {
		t.Fatalf("unexpected replay status: %d body=%s", replayRec.Code, replayRec.Body.String())
	}

	var replayEnv testEnvelope
	if err := json.Unmarshal(replayRec.Body.Bytes(), &replayEnv); err != nil {
		t.Fatalf("decode replay response: %v", err)
	}
	if replayEnv.Code != string(common.CodeReplayAccepted) {
		t.Fatalf("unexpected replay code: %s body=%s", replayEnv.Code, replayRec.Body.String())
	}

	var replayData testReplayData
	if err := json.Unmarshal(replayEnv.Data, &replayData); err != nil {
		t.Fatalf("decode replay data: %v", err)
	}
	if replayData.TaskID != createData.TaskID || replayData.Status != domain.NotificationTaskStatusQueued {
		t.Fatalf("unexpected replay data: %+v", replayData)
	}

	replayLogsReq := httptest.NewRequest(http.MethodGet, "/api/v1/notifications/"+createData.TaskID+"/replays", nil)
	replayLogsRec := httptest.NewRecorder()
	handler.ListReplayLogs(replayLogsRec, replayLogsReq)
	if replayLogsRec.Code != http.StatusOK {
		t.Fatalf("unexpected replay logs status: %d body=%s", replayLogsRec.Code, replayLogsRec.Body.String())
	}

	var replayLogsEnv testEnvelope
	if err := json.Unmarshal(replayLogsRec.Body.Bytes(), &replayLogsEnv); err != nil {
		t.Fatalf("decode replay logs response: %v", err)
	}
	var replayLogs []testReplayLogData
	if err := json.Unmarshal(replayLogsEnv.Data, &replayLogs); err != nil {
		t.Fatalf("decode replay logs data: %v", err)
	}
	if len(replayLogs) != 1 {
		t.Fatalf("expected 1 replay log, got %d", len(replayLogs))
	}
	if replayLogs[0].OperatorID != "ops-1" || replayLogs[0].ReplayReason != "credentials fixed" {
		t.Fatalf("unexpected replay log: %+v", replayLogs[0])
	}
}

func TestNotificationHandlerRejectsInvalidCreateReplayAndQueryRequests(t *testing.T) {
	repo := memory.NewNotificationTaskRepository()
	log, _ := zap.NewProduction()
	registry := adapter.NewRegistry(delivery.TimeoutConfig{})
	metricsSvc := obsmetrics.New()
	intakeSvc := intake.NewService(repo, registry, metricsSvc)
	opsSvc := ops.NewService(repo, log)
	handler := NewNotificationHandler(intakeSvc, opsSvc, log)

	createCases := []struct {
		name string
		body string
	}{
		{
			name: "missing_payload",
			body: `{"vendorCode":"mock-success","eventType":"subscription_paid","bizKey":"biz-missing-payload"}`,
		},
		{
			name: "invalid_json",
			body: `{"vendorCode":`,
		},
	}
	for _, tc := range createCases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/api/v1/notifications", bytes.NewBufferString(tc.body))
			handler.CreateNotification(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("expected 400, got %d body=%s", rec.Code, rec.Body.String())
			}
		})
	}

	task, created, err := repo.Create(context.Background(), domain.CreateTaskInput{
		TaskUUID:      "ntf_replay_guard",
		BizKey:        "biz-replay-guard",
		VendorCode:    "mock-success",
		EventType:     "subscription_paid",
		RequestMethod: "POST",
		TargetURL:     "mock://success",
		RequestBody:   map[string]any{"userId": 1},
		AcceptedAt:    time.Now().UTC(),
	})
	if err != nil || !created {
		t.Fatalf("create task: %v", err)
	}

	replayReq := httptest.NewRequest(http.MethodPost, "/api/v1/notifications/"+task.TaskUUID+"/replay", bytes.NewBufferString(`{"operatorId":"","operatorSource":"admin-console","reason":"fixed"}`))
	replayRec := httptest.NewRecorder()
	handler.ReplayNotification(replayRec, replayReq)
	if replayRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid replay body, got %d body=%s", replayRec.Code, replayRec.Body.String())
	}

	replayReq = httptest.NewRequest(http.MethodPost, "/api/v1/notifications/"+task.TaskUUID+"/replay", bytes.NewBufferString(`{"operatorId":"ops-1","operatorSource":"admin-console","reason":"fixed"}`))
	replayRec = httptest.NewRecorder()
	handler.ReplayNotification(replayRec, replayReq)
	if replayRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 for non-terminal replay, got %d body=%s", replayRec.Code, replayRec.Body.String())
	}

	failedReq := httptest.NewRequest(http.MethodGet, "/api/v1/notifications/failed?limit=0", nil)
	failedRec := httptest.NewRecorder()
	handler.ListFailedNotifications(failedRec, failedReq)
	if failedRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid failure query, got %d body=%s", failedRec.Code, failedRec.Body.String())
	}
}

