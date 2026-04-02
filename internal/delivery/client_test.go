package delivery

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestHTTPClientDoMockEndpoints(t *testing.T) {
	t.Parallel()

	client := NewHTTPClient()
	tests := []struct {
		name     string
		url      string
		wantCode int
		wantSub  string
	}{
		{name: "success", url: "mock://success", wantCode: http.StatusOK, wantSub: "ok"},
		{name: "retry", url: "mock://retry", wantCode: http.StatusServiceUnavailable, wantSub: "retry"},
		{name: "fail", url: "mock://fail", wantCode: http.StatusBadRequest, wantSub: "fail"},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			resp, err := client.Do(context.Background(), VendorRequest{Method: http.MethodPost, URL: tc.url})
			if err != nil {
				t.Fatalf("do failed: %v", err)
			}
			if resp.StatusCode != tc.wantCode {
				t.Fatalf("unexpected status code: got %d want %d", resp.StatusCode, tc.wantCode)
			}
			if !strings.Contains(string(resp.Body), tc.wantSub) {
				t.Fatalf("unexpected body: %s", string(resp.Body))
			}
		})
	}
}

func TestRequestTimeoutPrefersReadTimeoutAndFallsBackToConnectTimeout(t *testing.T) {
	t.Parallel()

	if got := requestTimeout(TimeoutConfig{ConnectTimeout: 2 * time.Second, ReadTimeout: 1500 * time.Millisecond}); got != 1500*time.Millisecond {
		t.Fatalf("expected read timeout to win, got %s", got)
	}
	if got := requestTimeout(TimeoutConfig{ConnectTimeout: 2 * time.Second}); got != 2*time.Second {
		t.Fatalf("expected connect timeout fallback, got %s", got)
	}
	if got := requestTimeout(TimeoutConfig{}); got != 10*time.Second {
		t.Fatalf("expected default timeout fallback, got %s", got)
	}
}

func TestHTTPClientDoHonorsReadTimeout(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(100 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"slow"}`))
	}))
	defer server.Close()

	client := NewHTTPClient()
	start := time.Now()
	_, err := client.Do(context.Background(), VendorRequest{
		Method: http.MethodGet,
		URL:    server.URL,
		Timeout: TimeoutConfig{
			ReadTimeout: 20 * time.Millisecond,
		},
	})
	if err == nil {
		t.Fatal("expected request to time out")
	}
	if elapsed := time.Since(start); elapsed > 250*time.Millisecond {
		t.Fatalf("timeout test took too long: %s", elapsed)
	}
	msg := strings.ToLower(err.Error())
	if !strings.Contains(msg, "timeout") && !strings.Contains(msg, "deadline exceeded") {
		t.Fatalf("expected timeout error, got %v", err)
	}
}
