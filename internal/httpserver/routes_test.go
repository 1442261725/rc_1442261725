package httpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	apihttp "rightcapital/internal/api/http"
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

type routeEnvelope struct {
	Code    string          `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

type routeCreateData struct {
	TaskID string                        `json:"taskId"`
	BizKey string                        `json:"bizKey"`
	Status domain.NotificationTaskStatus `json:"status"`
}

type routeTaskData struct {
	TaskID     string                        `json:"taskId"`
	BizKey     string                        `json:"bizKey"`
	VendorCode string                        `json:"vendorCode"`
	EventType  string                        `json:"eventType"`
	Status     domain.NotificationTaskStatus `json:"status"`
}

type routeReplayData struct {
	TaskID string                        `json:"taskId"`
	Status domain.NotificationTaskStatus `json:"status"`
}

type routeReplayLogData struct {
	OperatorID     string `json:"operatorId"`
	OperatorSource string `json:"operatorSource"`
	ReplayReason   string `json:"replayReason"`
}

func TestHandlerRoutesExposeNotificationLifecycleAndMetrics(t *testing.T) {
	repo := memory.NewNotificationTaskRepository()
	log, _ := zap.NewProduction()
	registry := adapter.NewRegistry(delivery.TimeoutConfig{})
	metricsSvc := obsmetrics.New()
	metricsSvc.ObserveIntakeRequest()
	metricsSvc.ObserveAcceptedTask()
	metricsSvc.ObserveDeliverySuccess("vendor-route", 100*time.Millisecond)
	intakeSvc := intake.NewService(repo, registry, metricsSvc)
	opsSvc := ops.NewService(repo, log)
	handler := apihttp.NewNotificationHandler(intakeSvc, opsSvc, log)
	router := NewHandler(handler, metricsSvc)

	createReq := httptest.NewRequest(http.MethodPost, "/api/v1/notifications", bytes.NewBufferString(`{"vendorCode":"mock-success","eventType":"subscription_paid","bizKey":"biz-route-1","payload":{"userId":456}}`))
	createRec := httptest.NewRecorder()
	router.ServeHTTP(createRec, createReq)
	if createRec.Code != http.StatusAccepted {
		t.Fatalf("unexpected create status: %d body=%s", createRec.Code, createRec.Body.String())
	}

	var createEnv routeEnvelope
	if err := json.Unmarshal(createRec.Body.Bytes(), &createEnv); err != nil {
		t.Fatalf("decode create response: %v", err)
	}
	if createEnv.Code != string(common.CodeAccepted) {
		t.Fatalf("unexpected create code: %s body=%s", createEnv.Code, createRec.Body.String())
	}
	var createData routeCreateData
	if err := json.Unmarshal(createEnv.Data, &createData); err != nil {
		t.Fatalf("decode create data: %v", err)
	}
	if createData.TaskID == "" || createData.Status != domain.NotificationTaskStatusQueued {
		t.Fatalf("unexpected create data: %+v", createData)
	}

	getReq := httptest.NewRequest(http.MethodGet, "/api/v1/notifications/"+createData.TaskID, nil)
	getRec := httptest.NewRecorder()
	router.ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusOK {
		t.Fatalf("unexpected get status: %d body=%s", getRec.Code, getRec.Body.String())
	}
	var getEnv routeEnvelope
	if err := json.Unmarshal(getRec.Body.Bytes(), &getEnv); err != nil {
		t.Fatalf("decode get response: %v", err)
	}
	var taskData routeTaskData
	if err := json.Unmarshal(getEnv.Data, &taskData); err != nil {
		t.Fatalf("decode task data: %v", err)
	}
	if taskData.TaskID != createData.TaskID || taskData.Status != domain.NotificationTaskStatusQueued {
		t.Fatalf("unexpected task data: %+v", taskData)
	}

	attemptsReq := httptest.NewRequest(http.MethodGet, "/api/v1/notifications/"+createData.TaskID+"/attempts", nil)
	attemptsRec := httptest.NewRecorder()
	router.ServeHTTP(attemptsRec, attemptsReq)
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
	router.ServeHTTP(replayRec, replayReq)
	if replayRec.Code != http.StatusAccepted {
		t.Fatalf("unexpected replay status: %d body=%s", replayRec.Code, replayRec.Body.String())
	}
	var replayEnv routeEnvelope
	if err := json.Unmarshal(replayRec.Body.Bytes(), &replayEnv); err != nil {
		t.Fatalf("decode replay response: %v", err)
	}
	if replayEnv.Code != string(common.CodeReplayAccepted) {
		t.Fatalf("unexpected replay code: %s body=%s", replayEnv.Code, replayRec.Body.String())
	}
	var replayData routeReplayData
	if err := json.Unmarshal(replayEnv.Data, &replayData); err != nil {
		t.Fatalf("decode replay data: %v", err)
	}
	if replayData.TaskID != createData.TaskID || replayData.Status != domain.NotificationTaskStatusQueued {
		t.Fatalf("unexpected replay data: %+v", replayData)
	}

	replayLogsReq := httptest.NewRequest(http.MethodGet, "/api/v1/notifications/"+createData.TaskID+"/replays", nil)
	replayLogsRec := httptest.NewRecorder()
	router.ServeHTTP(replayLogsRec, replayLogsReq)
	if replayLogsRec.Code != http.StatusOK {
		t.Fatalf("unexpected replay logs status: %d body=%s", replayLogsRec.Code, replayLogsRec.Body.String())
	}
	var replayLogsEnv routeEnvelope
	if err := json.Unmarshal(replayLogsRec.Body.Bytes(), &replayLogsEnv); err != nil {
		t.Fatalf("decode replay logs response: %v", err)
	}
	var replayLogs []routeReplayLogData
	if err := json.Unmarshal(replayLogsEnv.Data, &replayLogs); err != nil {
		t.Fatalf("decode replay logs data: %v", err)
	}
	if len(replayLogs) != 1 {
		t.Fatalf("expected 1 replay log, got %d", len(replayLogs))
	}
	if replayLogs[0].OperatorID != "ops-1" || replayLogs[0].ReplayReason != "credentials fixed" {
		t.Fatalf("unexpected replay log: %+v", replayLogs[0])
	}

	base := time.Now().UTC().Add(-time.Hour)
	failed, created, err := repo.Create(context.Background(), domain.CreateTaskInput{
		TaskUUID:      "ntf_route_failed",
		BizKey:        "biz-route-failed",
		VendorCode:    "vendor-route",
		EventType:     "event-a",
		RequestMethod: "POST",
		TargetURL:     "mock://fail",
		RequestBody:   map[string]any{"foo": "bar"},
		AcceptedAt:    base,
	})
	if err != nil || !created {
		t.Fatalf("create failed task: %v", err)
	}
	if _, err := repo.MarkQueued(context.Background(), failed.TaskUUID, base.Add(5*time.Minute)); err != nil {
		t.Fatalf("mark queued failed task: %v", err)
	}
	if _, err := repo.MarkProcessing(context.Background(), failed.TaskUUID, base.Add(10*time.Minute)); err != nil {
		t.Fatalf("mark processing failed task: %v", err)
	}
	if _, err := repo.MarkFailed(context.Background(), failed.TaskUUID, "HTTP_4XX_NON_RETRYABLE", "failed", base.Add(15*time.Minute)); err != nil {
		t.Fatalf("mark failed task: %v", err)
	}

	dead, created, err := repo.Create(context.Background(), domain.CreateTaskInput{
		TaskUUID:      "ntf_route_dead",
		BizKey:        "biz-route-dead",
		VendorCode:    "vendor-route",
		EventType:     "event-b",
		RequestMethod: "POST",
		TargetURL:     "mock://fail",
		RequestBody:   map[string]any{"foo": "bar"},
		AcceptedAt:    base,
	})
	if err != nil || !created {
		t.Fatalf("create dead task: %v", err)
	}
	if _, err := repo.MarkQueued(context.Background(), dead.TaskUUID, base.Add(5*time.Minute)); err != nil {
		t.Fatalf("mark queued dead task: %v", err)
	}
	if _, err := repo.MarkProcessing(context.Background(), dead.TaskUUID, base.Add(10*time.Minute)); err != nil {
		t.Fatalf("mark processing dead task: %v", err)
	}
	if _, err := repo.MarkDead(context.Background(), dead.TaskUUID, 6, "HTTP_5XX", "dead", base.Add(20*time.Minute)); err != nil {
		t.Fatalf("mark dead task: %v", err)
	}

	failedReq := httptest.NewRequest(http.MethodGet, "/api/v1/notifications/failed?vendorCode=vendor-route&from="+base.Add(1*time.Minute).Format(time.RFC3339)+"&to="+base.Add(30*time.Minute).Format(time.RFC3339), nil)
	failedRec := httptest.NewRecorder()
	router.ServeHTTP(failedRec, failedReq)
	if failedRec.Code != http.StatusOK || !strings.Contains(failedRec.Body.String(), failed.TaskUUID) {
		t.Fatalf("unexpected failed response: code=%d body=%s", failedRec.Code, failedRec.Body.String())
	}

	deadReq := httptest.NewRequest(http.MethodGet, "/api/v1/notifications/dead?vendorCode=vendor-route&from="+base.Add(1*time.Minute).Format(time.RFC3339)+"&to="+base.Add(30*time.Minute).Format(time.RFC3339), nil)
	deadRec := httptest.NewRecorder()
	router.ServeHTTP(deadRec, deadReq)
	if deadRec.Code != http.StatusOK || !strings.Contains(deadRec.Body.String(), dead.TaskUUID) {
		t.Fatalf("unexpected dead response: code=%d body=%s", deadRec.Code, deadRec.Body.String())
	}

	metricsReq := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	metricsRec := httptest.NewRecorder()
	router.ServeHTTP(metricsRec, metricsReq)
	if metricsRec.Code != http.StatusOK {
		t.Fatalf("unexpected metrics code: %d", metricsRec.Code)
	}
	if ct := metricsRec.Header().Get("Content-Type"); !strings.Contains(ct, "text/plain") {
		t.Fatalf("unexpected content type: %s", ct)
	}
	body := metricsRec.Body.String()
	if !strings.Contains(body, "notification_intake_requests_total") || !strings.Contains(body, "notification_delivery_success_total") {
		t.Fatalf("metrics body missing expected counters: %s", body)
	}
}

