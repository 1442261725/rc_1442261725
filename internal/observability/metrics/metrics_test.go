package metrics_test

import (
	"strings"
	"testing"
	"time"

	obsmetrics "rightcapital/internal/observability/metrics"
)

func TestServiceRenderPrometheusIncludesCoreMetrics(t *testing.T) {
	service := obsmetrics.New()
	service.ObserveIntakeRequest()
	service.ObserveAcceptedTask()
	service.ObserveDeliverySuccess("vendor-metrics", 250*time.Millisecond)
	service.ObserveDeliveryFailure("vendor-metrics", 125*time.Millisecond)
	service.ObserveRetry()
	service.ObserveDeadLetter()

	output := service.RenderPrometheus()
	checks := []string{
		`notification_intake_requests_total 1`,
		`notification_accepted_total 1`,
		`notification_delivery_success_total 1`,
		`notification_delivery_failure_total 1`,
		`notification_retry_total 1`,
		`notification_dead_letter_total 1`,
		`notification_delivery_latency_ms_count 2`,
		`notification_delivery_latency_ms_sum 375`,
		`notification_vendor_delivery_success_total{vendor="vendor-metrics"} 1`,
		`notification_vendor_delivery_failure_total{vendor="vendor-metrics"} 1`,
	}
	for _, want := range checks {
		if !strings.Contains(output, want) {
			t.Fatalf("expected metrics output to contain %q, got %s", want, output)
		}
	}
}
