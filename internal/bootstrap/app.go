package bootstrap

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	_ "github.com/lib/pq"

	"rightcapital/internal/adapter"
	apihttp "rightcapital/internal/api/http"
	"rightcapital/internal/config"
	"rightcapital/internal/delivery"
	"rightcapital/internal/httpserver"
	"rightcapital/internal/observability/metrics"
	"rightcapital/internal/repository"
	memoryrepo "rightcapital/internal/repository/memory"
	sqlrepo "rightcapital/internal/repository/sql"
	"rightcapital/internal/scanner"
	"rightcapital/internal/service/intake"
	"rightcapital/internal/service/ops"
	"rightcapital/internal/worker"

	"go.uber.org/zap"
)

type App struct {
	cfg        config.Config
	logger     *zap.Logger
	server     *httpserver.Server
	worker     *worker.DeliveryWorker
	scanner    *scanner.StuckTaskScanner
	cleanupFns []func() error
}

func Run(ctx context.Context) error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	baseLogger := zap.Must(zap.NewProduction())
	defer func() { _ = baseLogger.Sync() }()

	log := baseLogger.With(
		zap.String("app", cfg.AppName),
		zap.String("env", cfg.Env),
		zap.String("storage_driver", cfg.Storage.Driver),
	)

	repo, repoCleanup, err := buildRepository(cfg.Storage)
	if err != nil {
		return fmt.Errorf("build repository: %w", err)
	}

	metricsSvc := metrics.New()
	registry := adapter.NewRegistry(cfg.Outbound.Timeouts)
	intakeService := intake.NewService(repo, registry, metricsSvc)
	opsService := ops.NewService(repo, log)
	notificationHandler := apihttp.NewNotificationHandler(intakeService, opsService, log)
	httpClient := delivery.NewHTTPClient()
	executor := worker.NewExecutor(repo, registry, httpClient, metricsSvc)
	limiter := worker.NewVendorLimiter(cfg.Outbound)
	deliveryWorker := worker.NewDeliveryWorker(log, repo, executor, limiter, cfg.Outbound.WorkerCount)
	stuckScanner := scanner.NewStuckTaskScanner(repo, log, 30*time.Second, 5*time.Minute)

	app := &App{
		cfg:        cfg,
		logger:     log,
		server:     httpserver.New(cfg.HTTP, log, notificationHandler, metricsSvc),
		worker:     deliveryWorker,
		scanner:    stuckScanner,
		cleanupFns: []func() error{repoCleanup},
	}

	return app.Run(ctx)
}

func buildRepository(cfg config.StorageConfig) (repository.NotificationTaskRepository, func() error, error) {
	driver := strings.ToLower(strings.TrimSpace(cfg.Driver))
	switch driver {
	case "", "memory":
		return memoryrepo.NewNotificationTaskRepository(), func() error { return nil }, nil
	case "sql", "postgres", "postgresql":
		if strings.TrimSpace(cfg.DSN) == "" {
			return nil, nil, fmt.Errorf("storage dsn is required when STORAGE_DRIVER=%s", driver)
		}
		db, err := sql.Open("postgres", cfg.DSN)
		if err != nil {
			return nil, nil, fmt.Errorf("open sql database: %w", err)
		}
		cleanup := func() error {
			return db.Close()
		}
		return sqlrepo.New(db), cleanup, nil
	default:
		return nil, nil, fmt.Errorf("unsupported storage driver: %s", cfg.Driver)
	}
}

func (a *App) Run(ctx context.Context) error {
	defer a.cleanup()

	errCh := make(chan error, 3)
	go func() {
		errCh <- a.server.Start()
	}()
	go func() {
		errCh <- a.worker.Run(ctx)
	}()
	go func() {
		errCh <- a.scanner.Run(ctx)
	}()

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), a.cfg.HTTP.ShutdownTimeout)
		defer cancel()

		if err := a.server.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("shutdown server: %w", err)
		}
		return nil
	case err := <-errCh:
		if err != nil {
			return err
		}
		return nil
	}
}

func (a *App) cleanup() {
	for _, fn := range a.cleanupFns {
		if fn == nil {
			continue
		}
		if err := fn(); err != nil && a.logger != nil {
			a.logger.Error("cleanup failed", zap.Any("error", err))
		}
	}
}
