package intake_test

import (
	"context"
	"strings"
	"testing"

	"rightcapital/internal/adapter"
	"rightcapital/internal/common"
	"rightcapital/internal/delivery"
	"rightcapital/internal/domain"
	metrics "rightcapital/internal/observability/metrics"
	"rightcapital/internal/repository/memory"
	"rightcapital/internal/service/intake"
)

func TestServiceCreateIsIdempotentAndQueuesOnce(t *testing.T) {
	repo := memory.NewNotificationTaskRepository()
	registry := adapter.NewRegistry(delivery.TimeoutConfig{})
	service := intake.NewService(repo, registry, metrics.New())

	req := intake.CreateNotificationRequest{
		VendorCode: "mock-success",
		EventType:  "subscription_paid",
		BizKey:     "biz-001",
		Payload: map[string]any{
			"userId": 123,
		},
	}

	resp1, created1, err1 := service.Create(context.Background(), req)
	if err1 != nil {
		t.Fatalf("first create failed: %v", err1)
	}
	if !created1 {
		t.Fatalf("first create should be new")
	}
	if resp1 == nil || resp1.TaskID == "" {
		t.Fatalf("first create should return task id")
	}

	// Verify task is in QUEUED status
	task1, err := repo.GetByTaskUUID(context.Background(), resp1.TaskID)
	if err != nil {
		t.Fatalf("get task: %v", err)
	}
	if task1.Status != domain.NotificationTaskStatusQueued {
		t.Fatalf("expected task status QUEUED, got %s", task1.Status)
	}

	resp2, created2, err2 := service.Create(context.Background(), req)
	if err2 != nil {
		t.Fatalf("second create failed: %v", err2)
	}
	if created2 {
		t.Fatalf("second create should be deduplicated")
	}
	if resp2 == nil || resp2.TaskID != resp1.TaskID {
		t.Fatalf("second create should return existing task id, got %+v want %s", resp2, resp1.TaskID)
	}

	// Verify still only one task in queue
	task2, err := repo.GetByTaskUUID(context.Background(), resp2.TaskID)
	if err != nil {
		t.Fatalf("get task: %v", err)
	}
	if task2.Status != domain.NotificationTaskStatusQueued {
		t.Fatalf("expected task status QUEUED, got %s", task2.Status)
	}
}

func TestServiceValidationRejectsLengthAndVendorErrors(t *testing.T) {
	tests := []struct {
		name     string
		req      intake.CreateNotificationRequest
		wantCode common.Code
		wantSub  string
	}{
		{
			name: "vendor_code_too_long",
			req: intake.CreateNotificationRequest{
				VendorCode: strings.Repeat("a", 65),
				EventType:  "subscription_paid",
				BizKey:     "biz-001",
				Payload:    map[string]any{"userId": 1},
			},
			wantCode: common.CodeInvalidRequest,
			wantSub:  "vendorCode max length is 64",
		},
		{
			name: "event_type_too_long",
			req: intake.CreateNotificationRequest{
				VendorCode: "mock-success",
				EventType:  strings.Repeat("b", 65),
				BizKey:     "biz-001",
				Payload:    map[string]any{"userId": 1},
			},
			wantCode: common.CodeInvalidRequest,
			wantSub:  "eventType max length is 64",
		},
		{
			name: "biz_key_too_long",
			req: intake.CreateNotificationRequest{
				VendorCode: "mock-success",
				EventType:  "subscription_paid",
				BizKey:     strings.Repeat("c", 129),
				Payload:    map[string]any{"userId": 1},
			},
			wantCode: common.CodeInvalidRequest,
			wantSub:  "bizKey max length is 128",
		},
		{
			name: "source_system_too_long",
			req: intake.CreateNotificationRequest{
				VendorCode:   "mock-success",
				EventType:    "subscription_paid",
				BizKey:       "biz-001",
				SourceSystem: strings.Repeat("d", 65),
				Payload:      map[string]any{"userId": 1},
			},
			wantCode: common.CodeInvalidRequest,
			wantSub:  "sourceSystem max length is 64",
		},
		{
			name: "trace_id_too_long",
			req: intake.CreateNotificationRequest{
				VendorCode: "mock-success",
				EventType:  "subscription_paid",
				BizKey:     "biz-001",
				TraceID:    strings.Repeat("e", 129),
				Payload:    map[string]any{"userId": 1},
			},
			wantCode: common.CodeInvalidRequest,
			wantSub:  "traceId max length is 128",
		},
		{
			name: "unsupported_vendor",
			req: intake.CreateNotificationRequest{
				VendorCode: "unknown-vendor",
				EventType:  "subscription_paid",
				BizKey:     "biz-unsupported",
				Payload:    map[string]any{"userId": 1},
			},
			wantCode: common.CodeUnsupportedVendor,
			wantSub:  "vendorCode is not supported",
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			repo := memory.NewNotificationTaskRepository()
			registry := adapter.NewRegistry(delivery.TimeoutConfig{})
			service := intake.NewService(repo, registry, metrics.New())

			_, _, appErr := service.Create(context.Background(), tc.req)
			if appErr == nil {
				t.Fatal("expected validation error")
			}
			if appErr.Code != tc.wantCode {
				t.Fatalf("unexpected error code: got %s want %s", appErr.Code, tc.wantCode)
			}
			if !strings.Contains(strings.ToLower(appErr.Message), strings.ToLower(tc.wantSub)) {
				t.Fatalf("unexpected error message: got %q want substring %q", appErr.Message, tc.wantSub)
			}
		})
	}
}
