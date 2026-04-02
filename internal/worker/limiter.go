package worker

import (
	"context"
	"strings"
	"sync"

	"rightcapital/internal/config"
)

type VendorLimiter struct {
	defaultLimit int
	mu           sync.Mutex
	semaphores   map[string]chan struct{}
	overrides    map[string]int
}

func NewVendorLimiter(cfg config.OutboundConfig) *VendorLimiter {
	return &VendorLimiter{
		defaultLimit: cfg.DefaultConcurrency,
		semaphores:   map[string]chan struct{}{},
		overrides:    cfg.VendorConcurrency,
	}
}

func (l *VendorLimiter) Acquire(ctx context.Context, vendor string) (func(), error) {
	if l == nil {
		return func() {}, nil
	}
	limit := l.defaultLimit
	vendor = strings.ToLower(strings.TrimSpace(vendor))
	if override, ok := l.overrides[vendor]; ok {
		limit = override
	}
	if limit <= 0 {
		return func() {}, nil
	}
	ch := l.semaphore(vendor, limit)
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case ch <- struct{}{}:
		return func() { <-ch }, nil
	}
}

func (l *VendorLimiter) semaphore(vendor string, limit int) chan struct{} {
	l.mu.Lock()
	defer l.mu.Unlock()
	if ch, ok := l.semaphores[vendor]; ok {
		return ch
	}
	ch := make(chan struct{}, limit)
	l.semaphores[vendor] = ch
	return ch
}