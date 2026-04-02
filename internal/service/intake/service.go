package intake

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"rightcapital/internal/adapter"
	"rightcapital/internal/common"
	"rightcapital/internal/domain"
	"rightcapital/internal/observability/metrics"
	"rightcapital/internal/repository"
)

const (
	maxVendorCodeLen   = 64
	maxEventTypeLen    = 64
	maxBizKeyLen       = 128
	maxSourceSystemLen = 64
	maxTraceIDLen      = 128
)

type CreateNotificationRequest struct {
	VendorCode   string         `json:"vendorCode"`
	EventType    string         `json:"eventType"`
	BizKey       string         `json:"bizKey"`
	SourceSystem string         `json:"sourceSystem,omitempty"`
	TraceID      string         `json:"traceId,omitempty"`
	Priority     int            `json:"priority,omitempty"`
	Payload      map[string]any `json:"payload"`
	Metadata     map[string]any `json:"metadata,omitempty"`
}

type CreateNotificationResponse struct {
	TaskID string                        `json:"taskId"`
	BizKey string                        `json:"bizKey"`
	Status domain.NotificationTaskStatus `json:"status"`
}

type Service struct {
	repo     repository.NotificationTaskRepository
	registry *adapter.Registry
	metrics  *metrics.Service
}

func NewService(repo repository.NotificationTaskRepository, registry *adapter.Registry, metricsSvc *metrics.Service) *Service {
	return &Service{repo: repo, registry: registry, metrics: metricsSvc}
}

func (s *Service) Create(ctx context.Context, req CreateNotificationRequest) (*CreateNotificationResponse, bool, *common.AppError) {
	if s.metrics != nil {
		s.metrics.ObserveIntakeRequest()
	}
	if err := s.validate(req); err != nil {
		return nil, false, err
	}

	taskID, err := common.NewTaskID()
	if err != nil {
		return nil, false, common.WrapError(common.CodePersistenceWriteFail, http.StatusInternalServerError, "failed to generate task id", err)
	}

	defaultURL := resolveTargetURL(req.VendorCode)
	task, created, createErr := s.repo.Create(ctx, domain.CreateTaskInput{
		TaskUUID:      taskID,
		BizKey:        strings.TrimSpace(req.BizKey),
		VendorCode:    strings.TrimSpace(req.VendorCode),
		EventType:     strings.TrimSpace(req.EventType),
		SourceSystem:  strings.TrimSpace(req.SourceSystem),
		TraceID:       strings.TrimSpace(req.TraceID),
		RequestMethod: http.MethodPost,
		TargetURL:     defaultURL,
		RequestBody:   cloneMap(req.Payload),
		Priority:      req.Priority,
		MaxRetryCount: 6,
		AcceptedAt:    time.Now().UTC(),
	})
	if createErr != nil {
		return nil, false, common.WrapError(common.CodePersistenceWriteFail, http.StatusInternalServerError, "failed to persist notification task", createErr)
	}
	if !created {
		return &CreateNotificationResponse{TaskID: task.TaskUUID, BizKey: task.BizKey, Status: task.Status}, false, nil
	}

	// Mark as queued directly (no external broker needed)
	queuedTask, err := s.repo.MarkQueued(ctx, task.TaskUUID, time.Now().UTC())
	if err != nil {
		// Failed to mark as queued - this is a critical error
		// The task is in ACCEPTED status and will be recovered by StuckTaskScanner
		// Return success to avoid client retry causing duplicates
		return &CreateNotificationResponse{TaskID: task.TaskUUID, BizKey: task.BizKey, Status: task.Status}, true, nil
	}

	if s.metrics != nil {
		s.metrics.ObserveAcceptedTask()
	}

	return &CreateNotificationResponse{TaskID: queuedTask.TaskUUID, BizKey: queuedTask.BizKey, Status: queuedTask.Status}, true, nil
}

func (s *Service) Get(ctx context.Context, taskID string) (*domain.NotificationTask, *common.AppError) {
	task, err := s.repo.GetByTaskUUID(ctx, strings.TrimSpace(taskID))
	if err != nil {
		if errors.Is(err, repository.ErrTaskNotFound) {
			return nil, common.NewError(common.CodeTaskNotFound, http.StatusNotFound, "notification task not found")
		}
		return nil, common.WrapError(common.CodePersistenceWriteFail, http.StatusInternalServerError, "failed to load notification task", err)
	}
	return task, nil
}

func (s *Service) validate(req CreateNotificationRequest) *common.AppError {
	vendorCode := strings.TrimSpace(req.VendorCode)
	eventType := strings.TrimSpace(req.EventType)
	bizKey := strings.TrimSpace(req.BizKey)
	sourceSystem := strings.TrimSpace(req.SourceSystem)
	traceID := strings.TrimSpace(req.TraceID)

	if vendorCode == "" {
		return common.NewError(common.CodeMissingVendorCode, http.StatusBadRequest, "vendorCode is required")
	}
	if len(vendorCode) > maxVendorCodeLen {
		return common.NewError(common.CodeInvalidRequest, http.StatusBadRequest, fmt.Sprintf("vendorCode max length is %d", maxVendorCodeLen))
	}
	if s.registry != nil && !s.registry.Supports(vendorCode) {
		return common.NewError(common.CodeUnsupportedVendor, http.StatusBadRequest, "vendorCode is not supported")
	}
	if eventType == "" {
		return common.NewError(common.CodeMissingEventType, http.StatusBadRequest, "eventType is required")
	}
	if len(eventType) > maxEventTypeLen {
		return common.NewError(common.CodeInvalidRequest, http.StatusBadRequest, fmt.Sprintf("eventType max length is %d", maxEventTypeLen))
	}
	if bizKey == "" {
		return common.NewError(common.CodeMissingBizKey, http.StatusBadRequest, "bizKey is required")
	}
	if len(bizKey) > maxBizKeyLen {
		return common.NewError(common.CodeInvalidRequest, http.StatusBadRequest, fmt.Sprintf("bizKey max length is %d", maxBizKeyLen))
	}
	if len(sourceSystem) > maxSourceSystemLen {
		return common.NewError(common.CodeInvalidRequest, http.StatusBadRequest, fmt.Sprintf("sourceSystem max length is %d", maxSourceSystemLen))
	}
	if len(traceID) > maxTraceIDLen {
		return common.NewError(common.CodeInvalidRequest, http.StatusBadRequest, fmt.Sprintf("traceId max length is %d", maxTraceIDLen))
	}
	if req.Payload == nil {
		return common.NewError(common.CodeMissingPayload, http.StatusBadRequest, "payload is required")
	}
	return nil
}

func cloneMap(src map[string]any) map[string]any {
	if src == nil {
		return map[string]any{}
	}
	dst := make(map[string]any, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func resolveTargetURL(vendorCode string) string {
	switch strings.TrimSpace(strings.ToLower(vendorCode)) {
	case "mock-retry":
		return "mock://retry"
	case "mock-fail":
		return "mock://fail"
	case "mock-success", "mock", "default":
		return "mock://success"
	default:
		return ""
	}
}