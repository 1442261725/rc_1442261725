package worker

import (
	"context"
	"time"

	"rightcapital/internal/adapter"
	"rightcapital/internal/delivery"
	"rightcapital/internal/domain"
	"rightcapital/internal/observability/metrics"
	"rightcapital/internal/repository"
)

type Executor struct {
	repo     repository.NotificationTaskRepository
	registry *adapter.Registry
	client   *delivery.HTTPClient
	metrics  *metrics.Service
}

func NewExecutor(repo repository.NotificationTaskRepository, registry *adapter.Registry, client *delivery.HTTPClient, metricsSvc *metrics.Service) *Executor {
	return &Executor{repo: repo, registry: registry, client: client, metrics: metricsSvc}
}

func (e *Executor) Execute(ctx context.Context, task *domain.NotificationTask) error {
	processingAt := time.Now().UTC()
	updatedTask, err := e.repo.MarkProcessing(ctx, task.TaskUUID, processingAt)
	if err != nil {
		return err
	}

	vendorAdapter, ok := e.registry.Get(task.VendorCode)
	if !ok {
		decision := delivery.NonRetryableFailureDecision(0, "ADAPTER_NOT_FOUND", "adapter not found", "")
		return e.completeFailure(ctx, *updatedTask, decision, processingAt)
	}

	request, err := vendorAdapter.BuildRequest(*updatedTask)
	if err != nil {
		decision := delivery.NonRetryableFailureDecision(0, "REQUEST_BUILD_FAILED", err.Error(), "")
		return e.completeFailure(ctx, *updatedTask, decision, processingAt)
	}

	response, callErr := e.client.Do(ctx, request)
	decision := delivery.SuccessDecision(200, "")
	if callErr != nil {
		decision = vendorAdapter.ParseTransportError(callErr)
	} else {
		decision = vendorAdapter.ParseResponse(response)
	}
	latency := time.Since(processingAt)

	attempt := domain.NotificationAttemptLog{
		TaskID:              updatedTask.ID,
		AttemptNo:           updatedTask.RetryCount + 1,
		VendorCode:          updatedTask.VendorCode,
		RequestMethod:       request.Method,
		RequestURL:          request.URL,
		RequestHeaders:      request.Headers,
		ResponseCode:        intPtr(decision.HTTPStatus),
		ResponseBodySummary: decision.ResponseSummary,
		ResultType:          mapDecisionType(decision.ResultType),
		ErrorCode:           decision.ErrorCode,
		ErrorMessage:        decision.ErrorMessage,
		StartedAt:           processingAt,
		FinishedAt:          time.Now().UTC(),
		DurationMS:          latency.Milliseconds(),
		CreatedAt:           time.Now().UTC(),
	}
	if err := e.repo.AppendAttemptLog(ctx, updatedTask.TaskUUID, attempt); err != nil {
		return err
	}

	if decision.IsSuccess {
		if e.metrics != nil {
			e.metrics.ObserveDeliverySuccess(updatedTask.VendorCode, latency)
		}
		_, err := e.repo.MarkSuccess(ctx, updatedTask.TaskUUID, intPtr(decision.HTTPStatus), decision.ResponseSummary, time.Now().UTC())
		return err
	}
	if e.metrics != nil {
		e.metrics.ObserveDeliveryFailure(updatedTask.VendorCode, latency)
	}
	return e.completeFailure(ctx, *updatedTask, decision, time.Now().UTC())
}

func (e *Executor) completeFailure(ctx context.Context, task domain.NotificationTask, decision delivery.DeliveryDecision, at time.Time) error {
	if decision.IsRetryable {
		retryCount := task.RetryCount + 1
		if retryCount > task.MaxRetryCount {
			_, err := e.repo.MarkDead(ctx, task.TaskUUID, retryCount, decision.ErrorCode, decision.ErrorMessage, at)
			if err != nil {
				return err
			}
			if e.metrics != nil {
				e.metrics.ObserveDeadLetter()
			}
			return nil
		}

		bucket := BucketForRetryCount(retryCount)
		nextRetryAt := at.Add(RetryDelay(bucket))
		_, err := e.repo.MarkRetryWait(ctx, task.TaskUUID, retryCount, nextRetryAt, decision.ErrorCode, decision.ErrorMessage, at)
		if err != nil {
			return err
		}
		if e.metrics != nil {
			e.metrics.ObserveRetry()
		}
		return nil
	}

	_, err := e.repo.MarkFailed(ctx, task.TaskUUID, decision.ErrorCode, decision.ErrorMessage, at)
	if err != nil {
		return err
	}
	if e.metrics != nil {
		e.metrics.ObserveDeadLetter()
	}
	return nil
}

func mapDecisionType(value delivery.DeliveryDecisionType) domain.NotificationDeliveryResultType {
	switch value {
	case delivery.DeliveryDecisionTypeSuccess:
		return domain.NotificationDeliveryResultTypeSuccess
	case delivery.DeliveryDecisionTypeRetryableFailure:
		return domain.NotificationDeliveryResultTypeRetryableFailure
	default:
		return domain.NotificationDeliveryResultTypeNonRetryableFailure
	}
}

func intPtr(v int) *int { return &v }
