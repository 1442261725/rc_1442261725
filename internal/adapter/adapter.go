package adapter

import (
	"fmt"
	"strings"

	"rightcapital/internal/delivery"
	"rightcapital/internal/domain"
)

type VendorAdapter interface {
	VendorCode() string
	BuildRequest(task domain.NotificationTask) (delivery.VendorRequest, error)
	ParseResponse(resp delivery.HttpResponse) delivery.DeliveryDecision
	ParseTransportError(err error) delivery.DeliveryDecision
}

type Registry struct {
	adapters       map[string]VendorAdapter
	defaultAdapter VendorAdapter
}

func NewRegistry(timeout delivery.TimeoutConfig, adapters ...VendorAdapter) *Registry {
	registry := &Registry{
		adapters: make(map[string]VendorAdapter),
	}

	defaultAdapter := NewDefaultAdapter(timeout)
	registry.defaultAdapter = defaultAdapter
	registry.adapters[normalizeVendorCode(defaultAdapter.VendorCode())] = defaultAdapter
	registry.adapters["mock"] = defaultAdapter
	registry.adapters["mock-success"] = defaultAdapter
	registry.adapters["mock-retry"] = defaultAdapter
	registry.adapters["mock-fail"] = defaultAdapter

	for _, adapter := range adapters {
		_ = registry.Register(adapter)
	}

	return registry
}

func (r *Registry) Register(adapter VendorAdapter) error {
	if adapter == nil {
		return fmt.Errorf("adapter is nil")
	}

	code := normalizeVendorCode(adapter.VendorCode())
	if code == "" {
		return fmt.Errorf("adapter vendor code is empty")
	}

	if r.adapters == nil {
		r.adapters = make(map[string]VendorAdapter)
	}

	r.adapters[code] = adapter
	return nil
}

func (r *Registry) Supports(vendorCode string) bool {
	code := normalizeVendorCode(vendorCode)
	if code == "" {
		return false
	}
	_, ok := r.adapters[code]
	return ok
}

func (r *Registry) Get(vendorCode string) (VendorAdapter, bool) {
	code := normalizeVendorCode(vendorCode)
	if code == "" {
		return nil, false
	}

	adapter, ok := r.adapters[code]
	if ok {
		return adapter, true
	}

	if r.defaultAdapter != nil {
		return r.defaultAdapter, true
	}

	return nil, false
}

func normalizeVendorCode(vendorCode string) string {
	return strings.ToLower(strings.TrimSpace(vendorCode))
}