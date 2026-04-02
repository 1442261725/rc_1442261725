package adapter_test

import (
	"testing"
	"time"

	"rightcapital/internal/adapter"
	"rightcapital/internal/delivery"
	"rightcapital/internal/domain"
)

func TestRegistryPropagatesConfiguredTimeouts(t *testing.T) {
	timeouts := delivery.TimeoutConfig{
		ConnectTimeout: 1500 * time.Millisecond,
		ReadTimeout:    2300 * time.Millisecond,
		WriteTimeout:   3400 * time.Millisecond,
	}

	registry := adapter.NewRegistry(timeouts)
	vendorAdapter, ok := registry.Get("mock-success")
	if !ok {
		t.Fatal("expected default adapter to be registered")
	}

	req, err := vendorAdapter.BuildRequest(domain.NotificationTask{
		TargetURL:     "https://example.com/webhook",
		RequestMethod: "post",
		RequestBody:   map[string]any{"ok": true},
	})
	if err != nil {
		t.Fatalf("build request failed: %v", err)
	}
	if req.Timeout != timeouts {
		t.Fatalf("unexpected timeout config: got %+v want %+v", req.Timeout, timeouts)
	}
}

func TestRegistryRejectsUnknownVendorSupportCheck(t *testing.T) {
	registry := adapter.NewRegistry(delivery.TimeoutConfig{})
	if registry.Supports("unknown-vendor") {
		t.Fatal("unknown vendor should not be supported")
	}
	if !registry.Supports("mock-success") {
		t.Fatal("mock-success should be supported")
	}
}
