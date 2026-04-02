package common

import (
	"errors"
	"fmt"
	"net/http"
)

type Code string

const (
	CodeOK                   Code = "OK"
	CodeAccepted             Code = "ACCEPTED"
	CodeAlreadyAccepted      Code = "ALREADY_ACCEPTED"
	CodeReplayAccepted       Code = "REPLAY_ACCEPTED"
	CodeInvalidRequest       Code = "INVALID_REQUEST"
	CodeMissingVendorCode    Code = "MISSING_VENDOR_CODE"
	CodeMissingEventType     Code = "MISSING_EVENT_TYPE"
	CodeMissingBizKey        Code = "MISSING_BIZ_KEY"
	CodeMissingPayload       Code = "MISSING_PAYLOAD"
	CodeUnsupportedVendor    Code = "UNSUPPORTED_VENDOR"
	CodeDuplicateTask        Code = "DUPLICATE_TASK"
	CodeUnauthorized         Code = "UNAUTHORIZED_CALLER"
	CodeForbidden            Code = "FORBIDDEN_CALLER"
	CodeAdapterNotFound      Code = "ADAPTER_NOT_FOUND"
	CodeRequestBuildFailed   Code = "REQUEST_BUILD_FAILED"
	CodeSignatureBuildFailed Code = "SIGNATURE_BUILD_FAILED"
	CodeInvalidVendorConfig  Code = "INVALID_VENDOR_CONFIG"
	CodeHTTPConnectTimeout   Code = "HTTP_CONNECT_TIMEOUT"
	CodeHTTPReadTimeout      Code = "HTTP_READ_TIMEOUT"
	CodeHTTPConnectionError  Code = "HTTP_CONNECTION_ERROR"
	CodeHTTP429              Code = "HTTP_429"
	CodeHTTP5XX              Code = "HTTP_5XX"
	CodeHTTP4XXNonRetryable  Code = "HTTP_4XX_NON_RETRYABLE"
	CodeResponseParseFailed  Code = "RESPONSE_PARSE_FAILED"
	CodeVendorTemporaryFail  Code = "VENDOR_TEMPORARY_FAILURE"
	CodeVendorPermanentFail  Code = "VENDOR_PERMANENT_FAILURE"
	CodeTaskNotFound         Code = "TASK_NOT_FOUND"
	CodeTaskStateConflict    Code = "TASK_STATE_CONFLICT"
	CodePersistenceWriteFail Code = "PERSISTENCE_WRITE_FAILED"
	CodeQueuePublishFail     Code = "QUEUE_PUBLISH_FAILED"
	CodeRetryScheduleFail    Code = "RETRY_SCHEDULE_FAILED"
	CodeReplayNotAllowed     Code = "REPLAY_NOT_ALLOWED"
	CodeInternalError        Code = "INTERNAL_ERROR"
)

type AppError struct {
	Code       Code
	Message    string
	HTTPStatus int
	Err        error
}

func (e *AppError) Error() string {
	if e == nil {
		return ""
	}
	if e.Err == nil {
		return fmt.Sprintf("%s: %s", e.Code, e.Message)
	}
	return fmt.Sprintf("%s: %s: %v", e.Code, e.Message, e.Err)
}

func (e *AppError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

func NewError(code Code, httpStatus int, message string) *AppError {
	return &AppError{Code: code, Message: message, HTTPStatus: httpStatus}
}

func WrapError(code Code, httpStatus int, message string, err error) *AppError {
	if err == nil {
		return NewError(code, httpStatus, message)
	}
	return &AppError{Code: code, Message: message, HTTPStatus: httpStatus, Err: err}
}

func InternalServerError(err error) *AppError {
	return WrapError(CodeInternalError, http.StatusInternalServerError, "internal server error", err)
}

func AsAppError(err error) (*AppError, bool) {
	var appErr *AppError
	if errors.As(err, &appErr) {
		return appErr, true
	}
	return nil, false
}
