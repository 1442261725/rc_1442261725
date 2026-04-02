package worker_test

import (
	"context"
	"testing"
	"time"

	"rightcapital/internal/config"
	"rightcapital/internal/worker"
)

func TestVendorLimiterRespectsDefaultLimit(t *testing.T) {
	limiter := worker.NewVendorLimiter(config.OutboundConfig{DefaultConcurrency: 1})
	ctx := context.Background()

	release1, err := limiter.Acquire(ctx, "mock-success")
	if err != nil {
		t.Fatalf("first acquire failed: %v", err)
	}

	done := make(chan error, 1)
	go func() {
		release2, err := limiter.Acquire(ctx, "mock-success")
		if err == nil {
			release2()
		}
		done <- err
	}()

	select {
	case err := <-done:
		t.Fatalf("second acquire should block until release, got %v", err)
	case <-time.After(150 * time.Millisecond):
	}

	release1()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("second acquire failed after release: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("second acquire did not complete after release")
	}
}

func TestVendorLimiterUsesVendorOverrides(t *testing.T) {
	limiter := worker.NewVendorLimiter(config.OutboundConfig{
		DefaultConcurrency: 1,
		VendorConcurrency: map[string]int{
			"mock-retry": 2,
		},
	})
	ctx := context.Background()

	release1, err := limiter.Acquire(ctx, "mock-retry")
	if err != nil {
		t.Fatalf("first acquire failed: %v", err)
	}

	release2, err := limiter.Acquire(ctx, "mock-retry")
	if err != nil {
		t.Fatalf("second acquire for override vendor failed: %v", err)
	}

	done := make(chan error, 1)
	go func() {
		release3, err := limiter.Acquire(ctx, "mock-retry")
		if err == nil {
			release3()
		}
		done <- err
	}()

	select {
	case err := <-done:
		t.Fatalf("third acquire should block until one release, got %v", err)
	case <-time.After(150 * time.Millisecond):
	}

	release2()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("third acquire failed after release: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("third acquire did not complete after release")
	}

	release1()
}
