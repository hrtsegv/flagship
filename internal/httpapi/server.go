package httpapi

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/hrtsegv/flagship/internal/app"
)

// ServerOptions configures authentication, readiness, and observability.
type ServerOptions struct {
	Auth *app.AuthService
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
	registerDashboard(mux)

	ph := &projectHandler{svc: projects}
	eh := &environmentHandler{svc: environments}
	fh := &flagHandler{svc: flags, metrics: metrics}
	th := sdkTokenHandler{auth: options.Auth}
	admin := func(pattern string, handler http.HandlerFunc) {
		mux.HandleFunc(pattern, requireAuth(options.Auth, adminAccess, handler))
	}

	admin("POST /api/v1/projects", ph.create)
	admin("GET /api/v1/projects", ph.list)

	admin("POST /api/v1/projects/{projectID}/environments", eh.create)
	admin("GET /api/v1/projects/{projectID}/environments", eh.list)

	admin("POST /api/v1/environments/{environmentID}/flags", fh.create)
	admin("GET /api/v1/environments/{environmentID}/flags", fh.list)
	mux.HandleFunc("GET /api/v1/environments/{environmentID}/configuration", requireAuth(options.Auth, sdkReadAccess, fh.configuration))
	mux.HandleFunc("GET /api/v1/environments/{environmentID}/stream", requireAuth(options.Auth, sdkStreamAccess, fh.stream))

	admin("GET /api/v1/flags/{flagID}", fh.get)
	admin("PATCH /api/v1/flags/{flagID}", fh.update)
	admin("DELETE /api/v1/flags/{flagID}", fh.delete)
	admin("GET /api/v1/flags/{flagID}/history", fh.history)
	admin("POST /api/v1/flags/{flagID}/rollback", fh.rollback)

	admin("POST /api/v1/environments/{environmentID}/sdk-tokens", th.create)
	admin("GET /api/v1/environments/{environmentID}/sdk-tokens", th.list)
	admin("DELETE /api/v1/environments/{environmentID}/sdk-tokens/{tokenID}", th.revoke)

	return metrics.observe(mux, options.Logger)
}
