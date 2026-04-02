package adapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"rightcapital/internal/delivery"
	"rightcapital/internal/domain"
)

type DefaultAdapter struct {
	code    string
	timeout delivery.TimeoutConfig
}

func NewDefaultAdapter(timeout delivery.TimeoutConfig) *DefaultAdapter {
	if timeout.ConnectTimeout <= 0 {
		timeout.ConnectTimeout = 5 * time.Second
	}
	if timeout.ReadTimeout <= 0 {
		timeout.ReadTimeout = 10 * time.Second
	}
	if timeout.WriteTimeout <= 0 {
		timeout.WriteTimeout = 10 * time.Second
	}
	return &DefaultAdapter{
		code:    "default",
		timeout: timeout,
	}
}

func (a *DefaultAdapter) VendorCode() string {
	return a.code
}

func (a *DefaultAdapter) BuildRequest(task domain.NotificationTask) (delivery.VendorRequest, error) {
	if strings.TrimSpace(task.TargetURL) == "" {
		return delivery.VendorRequest{}, fmt.Errorf("target url is empty")
	}

	body, err := json.Marshal(task.RequestBody)
	if err != nil {
		return delivery.VendorRequest{}, fmt.Errorf("marshal request body: %w", err)
	}

	headers := make(map[string]string, len(task.RequestHeaders))
	for k, v := range task.RequestHeaders {
		headers[k] = v
	}

	if len(headers) == 0 {
		headers = map[string]string{
			"Content-Type": "application/json",
		}
	}

	method := strings.ToUpper(strings.TrimSpace(task.RequestMethod))
	if method == "" {
		method = "POST"
	}

	return delivery.VendorRequest{
		Method:  method,
		URL:     task.TargetURL,
		Headers: headers,
		Body:    body,
		Timeout: a.timeout,
	}, nil
}

func (a *DefaultAdapter) ParseResponse(resp delivery.HttpResponse) delivery.DeliveryDecision {
	summary := summarizeBytes(resp.Body)

	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return delivery.SuccessDecision(resp.StatusCode, summary)
	case resp.StatusCode == 429:
		return delivery.RetryableFailureDecision(resp.StatusCode, "HTTP_429", "rate limited by vendor", summary)
	case resp.StatusCode >= 500:
		return delivery.RetryableFailureDecision(resp.StatusCode, "HTTP_5XX", "vendor service unavailable", summary)
	default:
		return delivery.NonRetryableFailureDecision(resp.StatusCode, "HTTP_4XX_NON_RETRYABLE", "vendor rejected the request", summary)
	}
}

func (a *DefaultAdapter) ParseTransportError(err error) delivery.DeliveryDecision {
	if err == nil {
		return delivery.SuccessDecision(200, "")
	}

	if isTimeoutError(err) {
		return delivery.RetryableFailureDecision(504, "HTTP_READ_TIMEOUT", "request timed out", err.Error())
	}

	return delivery.RetryableFailureDecision(502, "HTTP_CONNECTION_ERROR", "transport error", err.Error())
}

func isTimeoutError(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}

	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}

	return strings.Contains(strings.ToLower(err.Error()), "timeout")
}

func summarizeBytes(body []byte) string {
	const limit = 256
	if len(body) <= limit {
		return string(body)
	}
	return string(body[:limit])
}