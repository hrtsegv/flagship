package httpapi

import (
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

type requestStats struct {
	count        uint64
	totalSeconds float64
}

type serverMetrics struct {
	mu       sync.Mutex
	requests map[string]requestStats

	activeStreams atomic.Int64
	liveStarts    atomic.Uint64
	replayStarts  atomic.Uint64
	resetStarts   atomic.Uint64
	setupErrors   atomic.Uint64
	writeErrors   atomic.Uint64
	overflows     func() uint64
}

func (m *serverMetrics) observe(next http.Handler, logger *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		response := &observedResponse{ResponseWriter: w}
		next.ServeHTTP(response, r)

		status := response.status
		if status == 0 {
			status = http.StatusOK
		}
		route := r.Pattern
		if status/100 == 3 {
			// Some mux redirects put the concrete URL path in Pattern.
			route = "redirect"
		} else if route == "" {
			route = "unmatched"
		}
		duration := time.Since(start)
		labels := fmt.Sprintf("route=%q,status=%q", route, strconv.Itoa(status))
		m.mu.Lock()
		stats := m.requests[labels]
		stats.count++
		stats.totalSeconds += duration.Seconds()
		m.requests[labels] = stats
		m.mu.Unlock()

		if logger != nil {
			level := slog.LevelInfo
			if status >= http.StatusInternalServerError {
				level = slog.LevelError
			}
			logger.LogAttrs(r.Context(), level, "http request",
				slog.String("route", route), slog.Int("status", status),
				slog.Float64("duration_ms", float64(duration)/float64(time.Millisecond)))
		}
	})
}

type observedResponse struct {
	http.ResponseWriter
	status int
}

func (w *observedResponse) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *observedResponse) WriteHeader(status int) {
	if w.status == 0 && (status >= 200 || status == http.StatusSwitchingProtocols) {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *observedResponse) Write(body []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(body)
}

func (m *serverMetrics) serveMetrics(w http.ResponseWriter, _ *http.Request) {
	m.mu.Lock()
	requests := maps.Clone(m.requests)
	m.mu.Unlock()

	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	labels := slices.Sorted(maps.Keys(requests))
	_, _ = fmt.Fprintln(w, "# TYPE flagship_http_requests_total counter")
	for _, key := range labels {
		_, _ = fmt.Fprintf(w, "flagship_http_requests_total{%s} %d\n", key, requests[key].count)
	}
	_, _ = fmt.Fprintln(w, "# TYPE flagship_http_request_duration_seconds_total counter")
	for _, key := range labels {
		_, _ = fmt.Fprintf(w, "flagship_http_request_duration_seconds_total{%s} %g\n", key, requests[key].totalSeconds)
	}
	_, _ = fmt.Fprintln(w, "# TYPE flagship_sse_active_streams gauge")
	_, _ = fmt.Fprintf(w, "flagship_sse_active_streams %d\n", m.activeStreams.Load())
	_, _ = fmt.Fprintln(w, "# TYPE flagship_sse_starts_total counter")
	_, _ = fmt.Fprintf(w, "flagship_sse_starts_total{mode=\"live\"} %d\n", m.liveStarts.Load())
	_, _ = fmt.Fprintf(w, "flagship_sse_starts_total{mode=\"replay\"} %d\n", m.replayStarts.Load())
	_, _ = fmt.Fprintf(w, "flagship_sse_starts_total{mode=\"reset\"} %d\n", m.resetStarts.Load())
	_, _ = fmt.Fprintln(w, "# TYPE flagship_sse_setup_errors_total counter")
	_, _ = fmt.Fprintf(w, "flagship_sse_setup_errors_total %d\n", m.setupErrors.Load())
	_, _ = fmt.Fprintln(w, "# TYPE flagship_sse_write_errors_total counter")
	_, _ = fmt.Fprintf(w, "flagship_sse_write_errors_total %d\n", m.writeErrors.Load())
	if m.overflows != nil {
		_, _ = fmt.Fprintln(w, "# TYPE flagship_sse_subscriber_overflows_total counter")
		_, _ = fmt.Fprintf(w, "flagship_sse_subscriber_overflows_total %d\n", m.overflows())
	}
}
