package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"rightcapital/internal/delivery"
)

type Config struct {
	AppName  string
	Env      string
	HTTP     HTTPConfig
	Logger   LoggerConfig
	Storage  StorageConfig
	Outbound OutboundConfig
}

type HTTPConfig struct {
	Addr            string
	ReadTimeout     time.Duration
	WriteTimeout    time.Duration
	IdleTimeout     time.Duration
	ShutdownTimeout time.Duration
}

type LoggerConfig struct {
	Level string
}

type StorageConfig struct {
	Driver string
	DSN    string
}

type OutboundConfig struct {
	Timeouts           delivery.TimeoutConfig
	DefaultConcurrency int
	VendorConcurrency  map[string]int
	WorkerCount        int // Number of concurrent delivery workers
}

func Load() (Config, error) {
	cfg := Config{
		AppName: getenv("APP_NAME", "notification-service"),
		Env:     getenv("APP_ENV", "local"),
		HTTP: HTTPConfig{
			Addr:            getenv("HTTP_ADDR", ":8080"),
			ReadTimeout:     5 * time.Second,
			WriteTimeout:    10 * time.Second,
			IdleTimeout:     60 * time.Second,
			ShutdownTimeout: 10 * time.Second,
		},
		Logger: LoggerConfig{Level: getenv("LOG_LEVEL", "info")},
		Storage: StorageConfig{
			Driver: getenv("STORAGE_DRIVER", "memory"),
			DSN:    getenv("STORAGE_DSN", ""),
		},
		Outbound: OutboundConfig{
			Timeouts: delivery.TimeoutConfig{
				ConnectTimeout: 5 * time.Second,
				ReadTimeout:    10 * time.Second,
				WriteTimeout:   10 * time.Second,
			},
			DefaultConcurrency: 8,
			VendorConcurrency:  map[string]int{},
		},
	}

	if err := overrideDurationFromEnv("HTTP_READ_TIMEOUT", &cfg.HTTP.ReadTimeout); err != nil {
		return Config{}, err
	}
	if err := overrideDurationFromEnv("HTTP_WRITE_TIMEOUT", &cfg.HTTP.WriteTimeout); err != nil {
		return Config{}, err
	}
	if err := overrideDurationFromEnv("HTTP_IDLE_TIMEOUT", &cfg.HTTP.IdleTimeout); err != nil {
		return Config{}, err
	}
	if err := overrideDurationFromEnv("HTTP_SHUTDOWN_TIMEOUT", &cfg.HTTP.ShutdownTimeout); err != nil {
		return Config{}, err
	}
	if err := overrideDurationFromEnv("OUTBOUND_CONNECT_TIMEOUT", &cfg.Outbound.Timeouts.ConnectTimeout); err != nil {
		return Config{}, err
	}
	if err := overrideDurationFromEnv("OUTBOUND_READ_TIMEOUT", &cfg.Outbound.Timeouts.ReadTimeout); err != nil {
		return Config{}, err
	}
	if err := overrideDurationFromEnv("OUTBOUND_WRITE_TIMEOUT", &cfg.Outbound.Timeouts.WriteTimeout); err != nil {
		return Config{}, err
	}
	cfg.Outbound.DefaultConcurrency = getenvInt("OUTBOUND_DEFAULT_CONCURRENCY", 8)
	vendorConcurrency, err := parseVendorConcurrency(getenv("OUTBOUND_VENDOR_CONCURRENCY", ""))
	if err != nil {
		return Config{}, err
	}
	cfg.Outbound.VendorConcurrency = vendorConcurrency
	cfg.Outbound.WorkerCount = getenvInt("OUTBOUND_WORKER_COUNT", 4)

	return cfg, nil
}

func getenv(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func getenvInt(key string, fallback int) int {
	value := strings.TrimSpace(getenv(key, ""))
	if value == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(value)
	if err != nil || parsed <= 0 {
		return fallback
	}
	return parsed
}

func overrideDurationFromEnv(key string, target *time.Duration) error {
	value := os.Getenv(key)
	if value == "" {
		return nil
	}

	d, err := time.ParseDuration(value)
	if err != nil {
		return fmt.Errorf("parse %s: %w", key, err)
	}

	*target = d
	return nil
}

func parseVendorConcurrency(raw string) (map[string]int, error) {
	result := map[string]int{}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return result, nil
	}
	for _, entry := range strings.Split(raw, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		parts := strings.SplitN(entry, "=", 2)
		if len(parts) != 2 {
			return nil, fmt.Errorf("parse OUTBOUND_VENDOR_CONCURRENCY: invalid entry %q", entry)
		}
		vendor := strings.ToLower(strings.TrimSpace(parts[0]))
		if vendor == "" {
			return nil, fmt.Errorf("parse OUTBOUND_VENDOR_CONCURRENCY: empty vendor")
		}
		value, err := strconv.Atoi(strings.TrimSpace(parts[1]))
		if err != nil || value <= 0 {
			return nil, fmt.Errorf("parse OUTBOUND_VENDOR_CONCURRENCY: invalid value for %s", vendor)
		}
		result[vendor] = value
	}
	return result, nil
}