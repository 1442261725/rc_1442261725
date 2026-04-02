package metrics

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

type Service struct {
	mu sync.RWMutex

	intakeRequests   int64
	acceptedTasks    int64
	deliverySuccess  int64
	deliveryFailure  int64
	retryCount       int64
	deadLetterCount  int64
	deliveryLatencyCount int64
	deliveryLatencySumMS int64

	vendorSuccess map[string]int64
	vendorFailure map[string]int64
}

func New() *Service {
	return &Service{
		vendorSuccess: map[string]int64{},
		vendorFailure: map[string]int64{},
	}
}

func (s *Service) ObserveIntakeRequest() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.intakeRequests++
}

func (s *Service) ObserveAcceptedTask() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.acceptedTasks++
}

func (s *Service) ObserveDeliverySuccess(vendor string, latency time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deliverySuccess++
	s.deliveryLatencyCount++
	s.deliveryLatencySumMS += latency.Milliseconds()
	s.vendorSuccess[normalizeLabel(vendor)]++
}

func (s *Service) ObserveDeliveryFailure(vendor string, latency time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deliveryFailure++
	s.deliveryLatencyCount++
	s.deliveryLatencySumMS += latency.Milliseconds()
	s.vendorFailure[normalizeLabel(vendor)]++
}

func (s *Service) ObserveRetry() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.retryCount++
}

func (s *Service) ObserveDeadLetter() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deadLetterCount++
}

func (s *Service) RenderPrometheus() string {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var b strings.Builder
	writeCounter := func(name string, value int64) {
		b.WriteString(name)
		b.WriteString(" ")
		b.WriteString(fmt.Sprintf("%d\n", value))
	}

	writeCounter("notification_intake_requests_total", s.intakeRequests)
	writeCounter("notification_accepted_total", s.acceptedTasks)
	writeCounter("notification_delivery_success_total", s.deliverySuccess)
	writeCounter("notification_delivery_failure_total", s.deliveryFailure)
	writeCounter("notification_retry_total", s.retryCount)
	writeCounter("notification_dead_letter_total", s.deadLetterCount)
	writeCounter("notification_delivery_latency_ms_count", s.deliveryLatencyCount)
	writeCounter("notification_delivery_latency_ms_sum", s.deliveryLatencySumMS)

	vendorNames := make([]string, 0, len(s.vendorSuccess)+len(s.vendorFailure))
	seen := map[string]struct{}{}
	for vendor := range s.vendorSuccess { seen[vendor]=struct{}{} }
	for vendor := range s.vendorFailure { seen[vendor]=struct{}{} }
	for vendor := range seen { vendorNames = append(vendorNames, vendor) }
	sort.Strings(vendorNames)
	for _, vendor := range vendorNames {
		b.WriteString(fmt.Sprintf("notification_vendor_delivery_success_total{vendor=%q} %d\n", vendor, s.vendorSuccess[vendor]))
		b.WriteString(fmt.Sprintf("notification_vendor_delivery_failure_total{vendor=%q} %d\n", vendor, s.vendorFailure[vendor]))
	}

	return b.String()
}

func normalizeLabel(vendor string) string {
	vendor = strings.ToLower(strings.TrimSpace(vendor))
	if vendor == "" {
		return "unknown"
	}
	return vendor
}