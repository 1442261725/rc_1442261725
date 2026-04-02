package delivery

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"time"
)

type HTTPClient struct {
	client *http.Client
}

func NewHTTPClient() *HTTPClient {
	return &HTTPClient{client: &http.Client{}}
}

func (c *HTTPClient) Do(ctx context.Context, req VendorRequest) (HttpResponse, error) {
	if strings.HasPrefix(req.URL, "mock://") {
		return handleMock(req.URL)
	}

	httpReq, err := http.NewRequestWithContext(ctx, req.Method, req.URL, bytes.NewReader(req.Body))
	if err != nil {
		return HttpResponse{}, err
	}
	for k, v := range req.Headers {
		httpReq.Header.Set(k, v)
	}

	client := *c.client
	client.Timeout = requestTimeout(req.Timeout)
	resp, err := client.Do(httpReq)
	if err != nil {
		return HttpResponse{}, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return HttpResponse{}, err
	}

	headers := make(map[string]string, len(resp.Header))
	for key, values := range resp.Header {
		if len(values) > 0 {
			headers[key] = values[0]
		}
	}

	return HttpResponse{StatusCode: resp.StatusCode, Headers: headers, Body: body}, nil
}

func requestTimeout(cfg TimeoutConfig) time.Duration {
	if cfg.ReadTimeout > 0 {
		return cfg.ReadTimeout
	}
	if cfg.ConnectTimeout > 0 {
		return cfg.ConnectTimeout
	}
	return 10 * time.Second
}

func handleMock(url string) (HttpResponse, error) {
	switch {
	case strings.HasPrefix(url, "mock://success"):
		return HttpResponse{StatusCode: http.StatusOK, Body: []byte(`{"status":"ok"}`)}, nil
	case strings.HasPrefix(url, "mock://retry"):
		return HttpResponse{StatusCode: http.StatusServiceUnavailable, Body: []byte(`{"status":"retry"}`)}, nil
	case strings.HasPrefix(url, "mock://fail"):
		return HttpResponse{StatusCode: http.StatusBadRequest, Body: []byte(`{"status":"fail"}`)}, nil
	default:
		return HttpResponse{StatusCode: http.StatusOK, Body: []byte(`{"status":"default"}`)}, nil
	}
}
