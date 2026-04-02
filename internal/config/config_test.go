package config_test

import (
	"testing"
	"time"

	"rightcapital/internal/config"
)

func TestLoadOutboundConfig(t *testing.T) {
	t.Setenv("OUTBOUND_CONNECT_TIMEOUT", "750ms")
	t.Setenv("OUTBOUND_READ_TIMEOUT", "1250ms")
	t.Setenv("OUTBOUND_WRITE_TIMEOUT", "1750ms")
	t.Setenv("OUTBOUND_DEFAULT_CONCURRENCY", "11")
	t.Setenv("OUTBOUND_VENDOR_CONCURRENCY", "mock-success=3,mock-retry=5")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("load config failed: %v", err)
	}

	if got := cfg.Outbound.Timeouts.ConnectTimeout; got != 750*time.Millisecond {
		t.Fatalf("unexpected connect timeout: %s", got)
	}
	if got := cfg.Outbound.Timeouts.ReadTimeout; got != 1250*time.Millisecond {
		t.Fatalf("unexpected read timeout: %s", got)
	}
	if got := cfg.Outbound.Timeouts.WriteTimeout; got != 1750*time.Millisecond {
		t.Fatalf("unexpected write timeout: %s", got)
	}
	if got := cfg.Outbound.DefaultConcurrency; got != 11 {
		t.Fatalf("unexpected default concurrency: %d", got)
	}
	if got := cfg.Outbound.VendorConcurrency["mock-success"]; got != 3 {
		t.Fatalf("unexpected mock-success vendor concurrency: %d", got)
	}
	if got := cfg.Outbound.VendorConcurrency["mock-retry"]; got != 5 {
		t.Fatalf("unexpected mock-retry vendor concurrency: %d", got)
	}
}
