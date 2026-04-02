package http

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"rightcapital/internal/common"
	"rightcapital/internal/service/intake"
	"rightcapital/internal/service/ops"

	"go.uber.org/zap"
)

type NotificationHandler struct {
	intakeService *intake.Service
	opsService    *ops.Service
	logger        *zap.Logger
}

func NewNotificationHandler(intakeService *intake.Service, opsService *ops.Service, logger *zap.Logger) *NotificationHandler {
	return &NotificationHandler{intakeService: intakeService, opsService: opsService, logger: logger}
}

func (h *NotificationHandler) CreateNotification(w http.ResponseWriter, r *http.Request) {
	var req intake.CreateNotificationRequest
	if err := common.DecodeJSON(r, &req); err != nil {
		_ = common.WriteJSON(w, http.StatusBadRequest, common.NewEnvelope(common.CodeInvalidRequest, "invalid request body", nil))
		return
	}

	resp, created, appErr := h.intakeService.Create(r.Context(), req)
	if appErr != nil {
		_ = common.WriteJSON(w, appErr.HTTPStatus, common.NewEnvelope(appErr.Code, appErr.Message, nil))
		return
	}

	code := common.CodeAccepted
	message := "notification accepted"
	if !created {
		code = common.CodeAlreadyAccepted
		message = "notification already accepted"
	}

	_ = common.WriteJSON(w, http.StatusAccepted, common.NewEnvelope(code, message, resp))
}

func (h *NotificationHandler) GetNotification(w http.ResponseWriter, r *http.Request) {
	taskID, err := extractTaskID(r.URL.Path)
	if err != nil {
		_ = common.WriteJSON(w, http.StatusBadRequest, common.NewEnvelope(common.CodeInvalidRequest, err.Error(), nil))
		return
	}

	task, appErr := h.intakeService.Get(r.Context(), taskID)
	if appErr != nil {
		_ = common.WriteJSON(w, appErr.HTTPStatus, common.NewEnvelope(appErr.Code, appErr.Message, nil))
		return
	}

	_ = common.WriteJSON(w, http.StatusOK, common.NewEnvelope(common.CodeOK, "success", task))
}

func (h *NotificationHandler) ListAttempts(w http.ResponseWriter, r *http.Request) {
	taskID, err := extractTaskIDWithSuffix(r.URL.Path, "/attempts")
	if err != nil {
		_ = common.WriteJSON(w, http.StatusBadRequest, common.NewEnvelope(common.CodeInvalidRequest, err.Error(), nil))
		return
	}

	attempts, appErr := h.opsService.ListAttempts(r.Context(), taskID)
	if appErr != nil {
		_ = common.WriteJSON(w, appErr.HTTPStatus, common.NewEnvelope(appErr.Code, appErr.Message, nil))
		return
	}

	_ = common.WriteJSON(w, http.StatusOK, common.NewEnvelope(common.CodeOK, "success", attempts))
}

func (h *NotificationHandler) ListReplayLogs(w http.ResponseWriter, r *http.Request) {
	taskID, err := extractTaskIDWithSuffix(r.URL.Path, "/replays")
	if err != nil {
		_ = common.WriteJSON(w, http.StatusBadRequest, common.NewEnvelope(common.CodeInvalidRequest, err.Error(), nil))
		return
	}

	logs, appErr := h.opsService.ListReplayLogs(r.Context(), taskID)
	if appErr != nil {
		_ = common.WriteJSON(w, appErr.HTTPStatus, common.NewEnvelope(appErr.Code, appErr.Message, nil))
		return
	}

	_ = common.WriteJSON(w, http.StatusOK, common.NewEnvelope(common.CodeOK, "success", logs))
}

func (h *NotificationHandler) ListFailedNotifications(w http.ResponseWriter, r *http.Request) {
	h.listTerminalNotifications(w, r, "failed")
}

func (h *NotificationHandler) ListDeadNotifications(w http.ResponseWriter, r *http.Request) {
	h.listTerminalNotifications(w, r, "dead")
}

func (h *NotificationHandler) listTerminalNotifications(w http.ResponseWriter, r *http.Request, status string) {
	query, appErr := parseTerminalTasksQuery(r)
	if appErr != nil {
		_ = common.WriteJSON(w, appErr.HTTPStatus, common.NewEnvelope(appErr.Code, appErr.Message, nil))
		return
	}
	query.Status = status

	items, appErr := h.opsService.ListTerminalTasks(r.Context(), query)
	if appErr != nil {
		_ = common.WriteJSON(w, appErr.HTTPStatus, common.NewEnvelope(appErr.Code, appErr.Message, nil))
		return
	}

	_ = common.WriteJSON(w, http.StatusOK, common.NewEnvelope(common.CodeOK, "success", items))
}

func (h *NotificationHandler) ReplayNotification(w http.ResponseWriter, r *http.Request) {
	taskID, err := extractTaskIDWithSuffix(r.URL.Path, "/replay")
	if err != nil {
		_ = common.WriteJSON(w, http.StatusBadRequest, common.NewEnvelope(common.CodeInvalidRequest, err.Error(), nil))
		return
	}

	var req ops.ReplayRequest
	if err := common.DecodeJSON(r, &req); err != nil {
		_ = common.WriteJSON(w, http.StatusBadRequest, common.NewEnvelope(common.CodeInvalidRequest, "invalid request body", nil))
		return
	}
	req.TaskID = taskID

	resp, appErr := h.opsService.Replay(r.Context(), req)
	if appErr != nil {
		_ = common.WriteJSON(w, appErr.HTTPStatus, common.NewEnvelope(appErr.Code, appErr.Message, nil))
		return
	}

	_ = common.WriteJSON(w, http.StatusAccepted, common.NewEnvelope(common.CodeReplayAccepted, "replay accepted", resp))
}

func parseTerminalTasksQuery(r *http.Request) (ops.TerminalTasksQuery, *common.AppError) {
	values := r.URL.Query()
	query := ops.TerminalTasksQuery{
		VendorCode: strings.TrimSpace(values.Get("vendorCode")),
		Status:     strings.TrimSpace(values.Get("status")),
		Limit:      100,
	}
	if rawLimit := strings.TrimSpace(values.Get("limit")); rawLimit != "" {
		limit, err := strconv.Atoi(rawLimit)
		if err != nil || limit <= 0 || limit > 200 {
			return ops.TerminalTasksQuery{}, common.NewError(common.CodeInvalidRequest, http.StatusBadRequest, "limit must be between 1 and 200")
		}
		query.Limit = limit
	}
	if rawFrom := strings.TrimSpace(values.Get("from")); rawFrom != "" {
		parsed, err := time.Parse(time.RFC3339, rawFrom)
		if err != nil {
			return ops.TerminalTasksQuery{}, common.NewError(common.CodeInvalidRequest, http.StatusBadRequest, "from must be RFC3339")
		}
		query.From = &parsed
	}
	if rawTo := strings.TrimSpace(values.Get("to")); rawTo != "" {
		parsed, err := time.Parse(time.RFC3339, rawTo)
		if err != nil {
			return ops.TerminalTasksQuery{}, common.NewError(common.CodeInvalidRequest, http.StatusBadRequest, "to must be RFC3339")
		}
		query.To = &parsed
	}
	return query, nil
}

func extractTaskID(path string) (string, error) {
	prefix := "/api/v1/notifications/"
	if !strings.HasPrefix(path, prefix) {
		return "", errors.New("invalid notification path")
	}
	taskID := strings.TrimSpace(strings.TrimPrefix(path, prefix))
	if taskID == "" || strings.Contains(taskID, "/") {
		return "", errors.New("taskId is required")
	}
	return taskID, nil
}

func extractTaskIDWithSuffix(path, suffix string) (string, error) {
	prefix := "/api/v1/notifications/"
	if !strings.HasPrefix(path, prefix) || !strings.HasSuffix(path, suffix) {
		return "", errors.New("invalid notification path")
	}
	trimmed := strings.TrimSuffix(strings.TrimPrefix(path, prefix), suffix)
	taskID := strings.TrimSpace(strings.Trim(trimmed, "/"))
	if taskID == "" || strings.Contains(taskID, "/") {
		return "", errors.New("taskId is required")
	}
	return taskID, nil
}
