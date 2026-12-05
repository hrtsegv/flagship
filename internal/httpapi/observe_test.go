package httpapi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hrtsegv/flagship/internal/app"
	"github.com/hrtsegv/flagship/internal/domain"
	"github.com/hrtsegv/flagship/internal/memory"
)

func TestObservability_UsesRouteTemplatesAndStatus(t *testing.T) {
	var logs bytes.Buffer
	envs := memory.NewEnvironmentRepository()
	flags := app.NewFlagService(memory.NewFlagRepository(), envs)
	h := NewServer(nil, nil, flags, ServerOptions{
		Auth:       testAuth(envs),
		Logger:     slog.New(slog.NewJSONHandler(&logs, nil)),
		CheckReady: func(context.Context) error { return errors.New("private-database-detail") },
	})
	for _, id := range []string{"private-id-a", "private-id-b"} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/environments/"+id+"/configuration?token=private-query", nil)
		adminRequest(req)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("configuration status = %d, want 404", rec.Code)
		}
	}
	doRequest(t, h, http.MethodGet, "/private-path", nil)
	redirect := doRequest(t, h, http.MethodGet, "/private-path/../healthz", nil)
	if redirect.Code/100 != 3 {
		t.Fatalf("unclean path = %d, want redirect", redirect.Code)
	}
	doRequest(t, h, http.MethodGet, "/readyz", nil)
	rec := doRequest(t, h, http.MethodGet, "/metrics", nil)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "text/plain; version=0.0.4; charset=utf-8" {
		t.Fatalf("metrics status/content type = %d / %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	for _, line := range []string{
		"flagship_http_requests_total{route=\"GET /api/v1/environments/{environmentID}/configuration\",status=\"404\"} 2",
		"flagship_http_requests_total{route=\"GET /readyz\",status=\"503\"} 1",
		"flagship_http_requests_total{route=\"unmatched\",status=\"404\"} 1",
		fmt.Sprintf("flagship_http_requests_total{route=\"redirect\",status=\"%d\"} 1", redirect.Code),
		"flagship_http_request_duration_seconds_total{route=\"GET /readyz\",status=\"503\"}",
	} {
		if !strings.Contains(rec.Body.String(), line) {
			t.Errorf("metrics missing %q\n%s", line, rec.Body.String())
		}
	}
	if got := logs.String(); !strings.Contains(got, `"level":"ERROR"`) ||
		!strings.Contains(got, `"route":"GET /readyz","status":503,"duration_ms":`) {
		t.Errorf("readiness error missing from request logs: %s", got)
	}
	if strings.Contains(logs.String(), "private-") || strings.Contains(rec.Body.String(), "private-") ||
		strings.Contains(logs.String(), testAdminToken) || strings.Contains(rec.Body.String(), testAdminToken) {
		t.Fatal("request telemetry leaked concrete paths, credentials, or database error details")
	}
}

type streamRecorder struct {
	*httptest.ResponseRecorder
	deadlines int
	flushes   int
	flush     func(int) error
}

func (w *streamRecorder) SetWriteDeadline(time.Time) error {
	w.deadlines++
	return nil
}

func (w *streamRecorder) FlushError() error {
	w.Flush()
	w.flushes++
	return w.flush(w.flushes)
}

func TestObservability_OversizedRequestStillClosesConnection(t *testing.T) {
	server := httptest.NewServer(newTestServer())
	defer server.Close()
	body := `{"key":"p","name":"p"}` + strings.Repeat(" ", maxRequestBodyBytes)
	clientReq, err := http.NewRequest(http.MethodPost, server.URL+"/api/v1/projects", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := server.Client().Do(adminRequest(clientReq))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusRequestEntityTooLarge || !resp.Close {
		t.Fatalf("oversized request: status %d, connection closed %t", resp.StatusCode, resp.Close)
	}
}

func TestObservability_TracksSSEAndPreservesResponseController(t *testing.T) {
	ctx := context.Background()
	envs := memory.NewEnvironmentRepository()
	if _, err := envs.Create(ctx, domain.Environment{ID: "e1", Key: "production"}); err != nil {
		t.Fatal(err)
	}
	repo := memory.NewFlagRepository()
	if _, err := repo.Create(ctx, domain.Flag{ID: "f1", EnvironmentID: "e1", Key: "flag"}); err != nil {
		t.Fatal(err)
	}
	h := NewServer(nil, nil, app.NewFlagService(repo, envs), ServerOptions{Auth: testAuth(envs), SubscriberOverflows: repo.SubscriberOverflows})
	for _, tc := range []struct {
		mode, since, event string
		frames             int
	}{
		{"live", "1", "", 1},
		{"replay", "0", "event: configuration.updated", 2},
		{"reset", "2", "event: configuration.reset", 2},
		{"write failure", "1", "", 1},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			requestCtx, cancel := context.WithTimeout(ctx, time.Second)
			defer cancel()
			req := httptest.NewRequest(http.MethodGet, "/api/v1/environments/e1/stream", nil).WithContext(requestCtx)
			req.Header.Set("Last-Event-ID", tc.since)
			w := &streamRecorder{
				ResponseRecorder: httptest.NewRecorder(),
				flush: func(frames int) error {
					body := doRequest(t, h, http.MethodGet, "/metrics", nil).Body.String()
					if !strings.Contains(body, "flagship_sse_active_streams 1\n") {
						t.Errorf("metrics did not count the active stream: %s", body)
					}
					if tc.mode == "write failure" {
						return errors.New("flush failed")
					}
					if frames == tc.frames {
						cancel()
					}
					return nil
				},
			}
			h.ServeHTTP(w, adminRequest(req))
			if w.Code != http.StatusOK || !w.Flushed || w.deadlines != tc.frames || !strings.Contains(w.Body.String(), tc.event) {
				t.Fatalf("stream: status %d, flushed %t, deadlines %d, body %q", w.Code, w.Flushed, w.deadlines, w.Body.String())
			}
		})
	}

	// Keep a repository subscriber deliberately unread until it overflows.
	_, _, _, unsubscribe, err := repo.SubscribeFrom(ctx, "e1", 1)
	if err != nil {
		t.Fatal(err)
	}
	defer unsubscribe()
	for range 20 {
		if _, err := repo.Update(ctx, "f1", domain.FlagPatch{}); err != nil {
			t.Fatal(err)
		}
	}
	body := doRequest(t, h, http.MethodGet, "/metrics", nil).Body.String()
	for _, line := range []string{
		"flagship_sse_active_streams 0",
		"flagship_sse_starts_total{mode=\"live\"} 1",
		"flagship_sse_starts_total{mode=\"replay\"} 1",
		"flagship_sse_starts_total{mode=\"reset\"} 1",
		"flagship_sse_write_errors_total 1",
		"flagship_sse_subscriber_overflows_total 1",
	} {
		if !strings.Contains(body, line+"\n") {
			t.Errorf("metrics missing %q\n%s", line, body)
		}
	}
}

type failedReplayRepository struct{ app.FlagRepository }

func (failedReplayRepository) SubscribeFrom(context.Context, string, int) ([]domain.ConfigEvent, bool, <-chan domain.ConfigEvent, func(), error) {
	return nil, false, nil, nil, errors.New("database replay failed")
}

func TestObservability_ReplayFailureReturnsHTTPErrorInsteadOfReset(t *testing.T) {
	envs := memory.NewEnvironmentRepository()
	if _, err := envs.Create(context.Background(), domain.Environment{ID: "e1", Key: "production"}); err != nil {
		t.Fatal(err)
	}
	flags := app.NewFlagService(failedReplayRepository{}, envs)
	h := NewServer(nil, nil, flags, ServerOptions{Auth: testAuth(envs)})
	rec := doRequest(t, h, http.MethodGet, "/api/v1/environments/e1/stream", nil)
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "configuration.reset") {
		t.Fatalf("stream response = %d %s, want 500 without reset", rec.Code, rec.Body.String())
	}
	body := doRequest(t, h, http.MethodGet, "/metrics", nil).Body.String()
	if !strings.Contains(body, "flagship_sse_setup_errors_total 1\n") ||
		!strings.Contains(body, "flagship_sse_starts_total{mode=\"reset\"} 0\n") {
		t.Fatalf("metrics did not distinguish replay failure from reset: %s", body)
	}
}
