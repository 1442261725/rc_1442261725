package delivery

import (
	"encoding/json"
	"time"
)

type TimeoutConfig struct {
	ConnectTimeout time.Duration
	ReadTimeout    time.Duration
	WriteTimeout   time.Duration
}

type VendorRequest struct {
	Method  string            `json:"method"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    json.RawMessage   `json:"body,omitempty"`
	Timeout TimeoutConfig     `json:"timeoutConfig"`
}

type HttpResponse struct {
	StatusCode int               `json:"statusCode"`
	Headers    map[string]string `json:"headers,omitempty"`
	Body       []byte            `json:"body,omitempty"`
}

type DeliveryDecisionType string

const (
	DeliveryDecisionTypeSuccess             DeliveryDecisionType = "SUCCESS"
	DeliveryDecisionTypeRetryableFailure    DeliveryDecisionType = "RETRYABLE_FAILURE"
	DeliveryDecisionTypeNonRetryableFailure DeliveryDecisionType = "NON_RETRYABLE_FAILURE"
)

type DeliveryDecision struct {
	ResultType      DeliveryDecisionType `json:"resultType"`
	IsSuccess       bool                 `json:"isSuccess"`
	IsRetryable     bool                 `json:"isRetryable"`
	HTTPStatus      int                  `json:"httpStatus"`
	ErrorCode       string               `json:"errorCode,omitempty"`
	ErrorMessage    string               `json:"errorMessage,omitempty"`
	ResponseSummary string               `json:"responseSummary,omitempty"`
}

func SuccessDecision(httpStatus int, responseSummary string) DeliveryDecision {
	return DeliveryDecision{
		ResultType:      DeliveryDecisionTypeSuccess,
		IsSuccess:       true,
		IsRetryable:     false,
		HTTPStatus:      httpStatus,
		ResponseSummary: responseSummary,
	}
}

func RetryableFailureDecision(httpStatus int, errorCode, errorMessage, responseSummary string) DeliveryDecision {
	return DeliveryDecision{
		ResultType:      DeliveryDecisionTypeRetryableFailure,
		IsSuccess:       false,
		IsRetryable:     true,
		HTTPStatus:      httpStatus,
		ErrorCode:       errorCode,
		ErrorMessage:    errorMessage,
		ResponseSummary: responseSummary,
	}
}

func NonRetryableFailureDecision(httpStatus int, errorCode, errorMessage, responseSummary string) DeliveryDecision {
	return DeliveryDecision{
		ResultType:      DeliveryDecisionTypeNonRetryableFailure,
		IsSuccess:       false,
		IsRetryable:     false,
		HTTPStatus:      httpStatus,
		ErrorCode:       errorCode,
		ErrorMessage:    errorMessage,
		ResponseSummary: responseSummary,
	}
}
