package domain

import "time"

type NotificationTaskStatus string

const (
	NotificationTaskStatusAccepted   NotificationTaskStatus = "ACCEPTED"
	NotificationTaskStatusQueued     NotificationTaskStatus = "QUEUED"
	NotificationTaskStatusProcessing NotificationTaskStatus = "PROCESSING"
	NotificationTaskStatusRetryWait  NotificationTaskStatus = "RETRY_WAIT"
	NotificationTaskStatusSuccess    NotificationTaskStatus = "SUCCESS"
	NotificationTaskStatusFailed     NotificationTaskStatus = "FAILED"
	NotificationTaskStatusDead       NotificationTaskStatus = "DEAD"
)

type NotificationDeliveryResultType string

const (
	NotificationDeliveryResultTypeSuccess             NotificationDeliveryResultType = "SUCCESS"
	NotificationDeliveryResultTypeRetryableFailure    NotificationDeliveryResultType = "RETRYABLE_FAILURE"
	NotificationDeliveryResultTypeNonRetryableFailure NotificationDeliveryResultType = "NON_RETRYABLE_FAILURE"
)

type NotificationTask struct {
	ID                  int64                  `json:"id"`
	TaskUUID            string                 `json:"taskId"`
	BizKey              string                 `json:"bizKey"`
	VendorCode          string                 `json:"vendorCode"`
	EventType           string                 `json:"eventType"`
	SourceSystem        string                 `json:"sourceSystem,omitempty"`
	TraceID             string                 `json:"traceId,omitempty"`
	RequestMethod       string                 `json:"requestMethod"`
	TargetURL           string                 `json:"targetUrl"`
	RequestHeaders      map[string]string      `json:"requestHeaders,omitempty"`
	RequestBody         map[string]any         `json:"requestBody"`
	Status              NotificationTaskStatus `json:"status"`
	Priority            int                    `json:"priority"`
	RetryCount          int                    `json:"retryCount"`
	MaxRetryCount       int                    `json:"maxRetryCount"`
	NextRetryAt         *time.Time             `json:"nextRetryAt,omitempty"`
	LastErrorCode       string                 `json:"lastErrorCode,omitempty"`
	LastErrorMessage    string                 `json:"lastErrorMessage,omitempty"`
	ResponseCode        *int                   `json:"responseCode,omitempty"`
	ResponseBodySummary string                 `json:"responseBodySummary,omitempty"`
	AcceptedAt          time.Time              `json:"acceptedAt"`
	QueuedAt            *time.Time             `json:"queuedAt,omitempty"`
	ProcessingAt        *time.Time             `json:"processingAt,omitempty"`
	SuccessAt           *time.Time             `json:"successAt,omitempty"`
	FailedAt            *time.Time             `json:"failedAt,omitempty"`
	DeadAt              *time.Time             `json:"deadAt,omitempty"`
	CreatedAt           time.Time              `json:"createdAt"`
	UpdatedAt           time.Time              `json:"updatedAt"`
	Version             int64                  `json:"version"`
}

type NotificationAttemptLog struct {
	ID                  int64                          `json:"id"`
	TaskID              int64                          `json:"taskId"`
	AttemptNo           int                            `json:"attemptNo"`
	VendorCode          string                         `json:"vendorCode"`
	RequestMethod       string                         `json:"requestMethod"`
	RequestURL          string                         `json:"requestUrl"`
	RequestHeaders      map[string]string              `json:"requestHeaders,omitempty"`
	RequestBodySummary  string                         `json:"requestBodySummary,omitempty"`
	ResponseCode        *int                           `json:"responseCode,omitempty"`
	ResponseBodySummary string                         `json:"responseBodySummary,omitempty"`
	ResultType          NotificationDeliveryResultType `json:"resultType"`
	ErrorType           string                         `json:"errorType,omitempty"`
	ErrorCode           string                         `json:"errorCode,omitempty"`
	ErrorMessage        string                         `json:"errorMessage,omitempty"`
	StartedAt           time.Time                      `json:"startedAt"`
	FinishedAt          time.Time                      `json:"finishedAt"`
	DurationMS          int64                          `json:"durationMs"`
	CreatedAt           time.Time                      `json:"createdAt"`
}

type NotificationTaskQueryFilter struct {
	VendorCode string
	Statuses   []NotificationTaskStatus
	From       *time.Time
	To         *time.Time
	Limit      int
}

type NotificationReplayLog struct {
	ID             int64     `json:"id"`
	TaskID         int64     `json:"taskId"`
	OperatorID     string    `json:"operatorId"`
	OperatorSource string    `json:"operatorSource"`
	ReplayReason   string    `json:"replayReason"`
	CreatedAt      time.Time `json:"createdAt"`
}

type CreateTaskInput struct {
	TaskUUID       string
	BizKey         string
	VendorCode     string
	EventType      string
	SourceSystem   string
	TraceID        string
	RequestMethod  string
	TargetURL      string
	RequestHeaders map[string]string
	RequestBody    map[string]any
	Priority       int
	MaxRetryCount  int
	AcceptedAt     time.Time
}
