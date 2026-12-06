package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDashboardAssetsAndAPIAuthorization(t *testing.T) {
	handler := newTestServer()
	for _, test := range []struct {
		path, contentType string
		status            int
	}{
		{"/", "", http.StatusFound},
		{"/dashboard/", "text/html", http.StatusOK},
		{"/dashboard/app.css", "text/css", http.StatusOK},
		{"/dashboard/app.js", "javascript", http.StatusOK},
		{"/dashboard/pennant.webp", "image/webp", http.StatusOK},
		{"/dashboard/unknown", "", http.StatusNotFound},
		{"/api/v1/projects", "application/json", http.StatusUnauthorized},
	} {
		t.Run(test.path, func(t *testing.T) {
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, test.path, nil))
			if response.Code != test.status {
				t.Fatalf("status = %d, want %d", response.Code, test.status)
			}
			if !strings.Contains(response.Header().Get("Content-Type"), test.contentType) {
				t.Errorf("unexpected content type %q", response.Header().Get("Content-Type"))
			}
			if test.path == "/" && response.Header().Get("Location") != "/dashboard/" {
				t.Errorf("unexpected dashboard redirect %q", response.Header().Get("Location"))
			}
			if test.path == "/dashboard/" {
				policy := response.Header().Get("Content-Security-Policy")
				if !strings.Contains(policy, "frame-ancestors 'none'") || !strings.Contains(policy, "script-src 'self'") {
					t.Errorf("unexpected dashboard content security policy %q", policy)
				}
			}
		})
	}
}
