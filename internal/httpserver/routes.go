package httpserver

import (
	"net/http"

	apihttp "rightcapital/internal/api/http"
	"rightcapital/internal/common"
	"rightcapital/internal/observability/metrics"
)

func NewHandler(notificationHandler *apihttp.NotificationHandler, metricsSvc *metrics.Service) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", healthHandler)
	mux.HandleFunc("GET /metrics", metricsHandler(metricsSvc))
	mux.HandleFunc("POST /api/v1/notifications", notificationHandler.CreateNotification)
	mux.HandleFunc("GET /api/v1/notifications/failed", notificationHandler.ListFailedNotifications)
	mux.HandleFunc("GET /api/v1/notifications/dead", notificationHandler.ListDeadNotifications)
	mux.HandleFunc("GET /api/v1/notifications/", notificationHandler.GetNotification)
	mux.HandleFunc("GET /api/v1/notifications/{taskId}/attempts", notificationHandler.ListAttempts)
	mux.HandleFunc("GET /api/v1/notifications/{taskId}/replays", notificationHandler.ListReplayLogs)
	mux.HandleFunc("POST /api/v1/notifications/{taskId}/replay", notificationHandler.ReplayNotification)
	return mux
}

func healthHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		return
	}

	_ = common.WriteJSON(w, http.StatusOK, common.NewEnvelope(common.CodeOK, "ok", map[string]string{"status": "up"}))
}

func metricsHandler(metricsSvc *metrics.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		if metricsSvc == nil {
			_, _ = w.Write([]byte(""))
			return
		}
		_, _ = w.Write([]byte(metricsSvc.RenderPrometheus()))
	}
}