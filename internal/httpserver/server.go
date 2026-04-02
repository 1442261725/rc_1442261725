package httpserver

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	apihttp "rightcapital/internal/api/http"
	"rightcapital/internal/config"
	"rightcapital/internal/observability/metrics"

	"go.uber.org/zap"
)

type Server struct {
	log  *zap.Logger
	http *http.Server
}

func New(cfg config.HTTPConfig, log *zap.Logger, notificationHandler *apihttp.NotificationHandler, metricsSvc *metrics.Service) *Server {
	handler := Chain(
		NewHandler(notificationHandler, metricsSvc),
		RequestID(),
		AccessLog(log),
		Recover(log),
	)

	httpServer := &http.Server{
		Addr:              cfg.Addr,
		Handler:           handler,
		ReadTimeout:       cfg.ReadTimeout,
		WriteTimeout:      cfg.WriteTimeout,
		IdleTimeout:       cfg.IdleTimeout,
		ReadHeaderTimeout: cfg.ReadTimeout,
	}

	return &Server{log: log, http: httpServer}
}

func (s *Server) Start() error {
	s.log.Info("http server starting", zap.String("addr", s.http.Addr))
	err := s.http.ListenAndServe()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("listen and serve: %w", err)
	}
	return nil
}

func (s *Server) Shutdown(ctx context.Context) error {
	return s.http.Shutdown(ctx)
}