package httpapi

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/hrtsegv/flagship/internal/app"
)

// ServerOptions configures readiness and observability.
type ServerOptions struct {
	// A nil CheckReady leaves readiness unavailable.
	CheckReady func(context.Context) error
	// A nil Logger disables request logging.
	Logger *slog.Logger
	// SubscriberOverflows supplies the number of subscribers evicted for a full buffer.
	SubscriberOverflows func() uint64
}

// NewServer wires the HTTP routes to their handlers.
func NewServer(projects *app.ProjectService, environments *app.EnvironmentService, flags *app.FlagService, options ServerOptions) http.Handler {
	mux := http.NewServeMux()
	metrics := &serverMetrics{
		requests:  make(map[string]requestStats),
		overflows: options.SubscriberOverflows,
	}

	mux.HandleFunc("GET /healthz", live)
	mux.HandleFunc("GET /readyz", readiness(options.CheckReady))
	mux.HandleFunc("GET /metrics", metrics.serveMetrics)

	ph := &projectHandler{svc: projects}
	eh := &environmentHandler{svc: environments}
	fh := &flagHandler{svc: flags, metrics: metrics}

	mux.HandleFunc("POST /api/v1/projects", ph.create)
	mux.HandleFunc("GET /api/v1/projects", ph.list)

	mux.HandleFunc("POST /api/v1/projects/{projectID}/environments", eh.create)
	mux.HandleFunc("GET /api/v1/projects/{projectID}/environments", eh.list)

	mux.HandleFunc("POST /api/v1/environments/{environmentID}/flags", fh.create)
	mux.HandleFunc("GET /api/v1/environments/{environmentID}/flags", fh.list)
	mux.HandleFunc("GET /api/v1/environments/{environmentID}/configuration", fh.configuration)
	mux.HandleFunc("GET /api/v1/environments/{environmentID}/stream", fh.stream)

	mux.HandleFunc("GET /api/v1/flags/{flagID}", fh.get)
	mux.HandleFunc("PATCH /api/v1/flags/{flagID}", fh.update)
	mux.HandleFunc("DELETE /api/v1/flags/{flagID}", fh.delete)

	return metrics.observe(mux, options.Logger)
}
