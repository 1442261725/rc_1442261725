package ops

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"rightcapital/internal/common"
	"rightcapital/internal/domain"
	"rightcapital/internal/repository"

	"go.uber.org/zap"
)

type ReplayRequest struct {
	TaskID         string `json:"-"`
	OperatorID     string `json:"operatorId"`
	OperatorSource string `json:"operatorSource"`
	Reason         string `json:"reason"`
}

type ReplayResponse struct {
	TaskID string                        `json:"taskId"`
	Status domain.NotificationTaskStatus `json:"status"`
}

type TerminalTasksQuery struct {
	VendorCode string
	Status     string
	From       *time.Time
	To         *time.Time
	Limit      int
}

type Service struct {
	repo repository.NotificationTaskRepository
	log  *zap.Logger
}

func NewService(repo repository.NotificationTaskRepository, log *zap.Logger) *Service {
	return &Service{repo: repo, log: log}
}

func (s *Service) ListAttempts(ctx context.Context, taskID string) ([]domain.NotificationAttemptLog, *common.AppError) {
	task, err := s.repo.GetByTaskUUID(ctx, strings.TrimSpace(taskID))
	if err != nil {
		if errors.Is(err, repository.ErrTaskNotFound) {
			return nil, common.NewError(common.CodeTaskNotFound, http.StatusNotFound, "notification task not found")
		}
		return nil, common.WrapError(common.CodePersistenceWriteFail, http.StatusInternalServerError, "failed to load notification task", err)
	}

	attempts, err := s.repo.ListAttemptLogs(ctx, task.TaskUUID)
	if err != nil {
		return nil, common.WrapError(common.CodePersistenceWriteFail, http.StatusInternalServerError, "failed to load attempt logs", err)
	}
	return attempts, nil
}

func (s *Service) ListReplayLogs(ctx context.Context, taskID string) ([]domain.NotificationReplayLog, *common.AppError) {
	task, err := s.repo.GetByTaskUUID(ctx, strings.TrimSpace(taskID))
	if err != nil {
		if errors.Is(err, repository.ErrTaskNotFound) {
			return nil, common.NewError(common.CodeTaskNotFound, http.StatusNotFound, "notification task not found")
		}
		return nil, common.WrapError(common.CodePersistenceWriteFail, http.StatusInternalServerError, "failed to load notification task", err)
	}

	logs, err := s.repo.ListReplayLogs(ctx, task.TaskUUID)
	if err != nil {
		return nil, common.WrapError(common.CodePersistenceWriteFail, http.StatusInternalServerError, "failed to load replay logs", err)
	}
	return logs, nil
}

func (s *Service) ListTerminalTasks(ctx context.Context, query TerminalTasksQuery) ([]domain.NotificationTask, *common.AppError) {
	statuses, appErr := parseTerminalStatuses(query.Status)
	if appErr != nil {
		return nil, appErr
	}
	items, err := s.repo.ListTasksByFilter(ctx, domain.NotificationTaskQueryFilter{
		VendorCode: strings.TrimSpace(query.VendorCode),
		Statuses:   statuses,
		From:       query.From,
		To:         query.To,
		Limit:      query.Limit,
	})
	if err != nil {
		return nil, common.WrapError(common.CodePersistenceWriteFail, http.StatusInternalServerError, "failed to load terminal tasks", err)
	}
	return items, nil
}

func (s *Service) ListFailedTasks(ctx context.Context, vendorCode string, from, to time.Time) ([]domain.NotificationTask, *common.AppError) {
	return s.listByStatuses(ctx, vendorCode, from, to, domain.NotificationTaskStatusFailed)
}

func (s *Service) ListDeadTasks(ctx context.Context, vendorCode string, from, to time.Time) ([]domain.NotificationTask, *common.AppError) {
	return s.listByStatuses(ctx, vendorCode, from, to, domain.NotificationTaskStatusDead)
}

func (s *Service) listByStatuses(ctx context.Context, vendorCode string, from, to time.Time, statuses ...domain.NotificationTaskStatus) ([]domain.NotificationTask, *common.AppError) {
	filter := domain.NotificationTaskQueryFilter{
		VendorCode: strings.TrimSpace(vendorCode),
		Statuses:   statuses,
		Limit:      100,
	}
	if !from.IsZero() {
		filter.From = &from
	}
	if !to.IsZero() {
		filter.To = &to
	}
	items, err := s.repo.ListTasksByFilter(ctx, filter)
	if err != nil {
		return nil, common.WrapError(common.CodePersistenceWriteFail, http.StatusInternalServerError, "failed to load terminal tasks", err)
	}
	return items, nil
}

func (s *Service) Replay(ctx context.Context, req ReplayRequest) (*ReplayResponse, *common.AppError) {
	req.TaskID = strings.TrimSpace(req.TaskID)
	req.OperatorID = strings.TrimSpace(req.OperatorID)
	req.OperatorSource = strings.TrimSpace(req.OperatorSource)
	req.Reason = strings.TrimSpace(req.Reason)

	if req.TaskID == "" {
		return nil, common.NewError(common.CodeTaskNotFound, http.StatusBadRequest, "taskId is required")
	}
	if req.OperatorID == "" || req.OperatorSource == "" || req.Reason == "" {
		return nil, common.NewError(common.CodeInvalidRequest, http.StatusBadRequest, "operatorId, operatorSource and reason are required")
	}

	task, err := s.repo.GetByTaskUUID(ctx, req.TaskID)
	if err != nil {
		if errors.Is(err, repository.ErrTaskNotFound) {
			return nil, common.NewError(common.CodeTaskNotFound, http.StatusNotFound, "notification task not found")
		}
		return nil, common.WrapError(common.CodePersistenceWriteFail, http.StatusInternalServerError, "failed to load notification task", err)
	}

	if task.Status != domain.NotificationTaskStatusFailed && task.Status != domain.NotificationTaskStatusDead {
		return nil, common.NewError(common.CodeReplayNotAllowed, http.StatusConflict, "manual replay is only allowed for FAILED and DEAD tasks")
	}

	if s.log != nil {
		s.log.Info("manual replay requested",
			zap.String("task_id", task.TaskUUID),
			zap.String("biz_key", task.BizKey),
			zap.String("vendor_code", task.VendorCode),
			zap.String("operator_id", req.OperatorID),
			zap.String("operator_source", req.OperatorSource),
			zap.String("reason", req.Reason),
		)
	}

	now := time.Now().UTC()
	if err := s.repo.AppendReplayLog(ctx, task.TaskUUID, domain.NotificationReplayLog{
		TaskID:         task.ID,
		OperatorID:     req.OperatorID,
		OperatorSource: req.OperatorSource,
		ReplayReason:   req.Reason,
		CreatedAt:      now,
	}); err != nil {
		return nil, common.WrapError(common.CodePersistenceWriteFail, http.StatusInternalServerError, "failed to persist replay audit", err)
	}

	queuedTask, err := s.repo.MarkReplayQueued(ctx, task.TaskUUID, now)
	if err != nil {
		return nil, common.WrapError(common.CodePersistenceWriteFail, http.StatusInternalServerError, "failed to mark task queued", err)
	}

	// Task is now in QUEUED status and will be picked up by worker
	// No external broker needed

	if s.log != nil {
		s.log.Info("manual replay accepted",
			zap.String("task_id", queuedTask.TaskUUID),
			zap.String("status", string(queuedTask.Status)),
		)
	}

	return &ReplayResponse{TaskID: queuedTask.TaskUUID, Status: queuedTask.Status}, nil
}

func parseTerminalStatuses(value string) ([]domain.NotificationTaskStatus, *common.AppError) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "failed":
		return []domain.NotificationTaskStatus{domain.NotificationTaskStatusFailed}, nil
	case "dead":
		return []domain.NotificationTaskStatus{domain.NotificationTaskStatusDead}, nil
	case "failed,dead", "dead,failed", "all":
		return []domain.NotificationTaskStatus{domain.NotificationTaskStatusFailed, domain.NotificationTaskStatusDead}, nil
	default:
		return nil, common.NewError(common.CodeInvalidRequest, http.StatusBadRequest, "unsupported status filter")
	}
}