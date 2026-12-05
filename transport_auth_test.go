package flagship_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	flagship "github.com/hrtsegv/flagship"
)

func TestSync_ReturnsPermanentAuthAndEnvironmentFailures(t *testing.T) {
	const token = "test-sdk-token"
	for _, tc := range []struct {
		phase string
		code  int
	}{
		{"bootstrap", http.StatusUnauthorized},
		{"stream", http.StatusForbidden},
		{"recovery", http.StatusNotFound},
	} {
		t.Run(tc.phase, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer "+token {
					t.Error("snapshot or stream request missing its bearer token")
				}
				if tc.phase == "recovery" && strings.HasSuffix(r.URL.Path, "/stream") {
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = fmt.Fprint(w, "event: configuration.reset\ndata: {\"environment\":\"production\"}\n\n")
					w.(http.Flusher).Flush()
					<-r.Context().Done()
					return
				}
				w.WriteHeader(tc.code)
			}))
			defer server.Close()

			var snapshot *flagship.Snapshot
			if tc.phase != "bootstrap" {
				snapshot = flagship.NewSnapshot("production", 1, []flagship.Flag{{Key: "a", Enabled: true}})
			}
			client := flagship.NewClient(snapshot)
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			err := flagship.Sync(ctx, client, flagship.SyncConfig{
				BaseURL: server.URL, EnvironmentID: "e1", Token: token,
				OnError: func(error) { t.Error("terminal HTTP response was reported as a retry") },
			})
			var status *flagship.HTTPStatusError
			if !errors.As(err, &status) || status.StatusCode != tc.code {
				t.Fatalf("Sync() = %v, want HTTP status %d", err, tc.code)
			}
			if client.Bool("a", false) != (snapshot != nil) {
				t.Fatal("failed synchronization changed the last valid state")
			}
		})
	}
}

func TestFetchSnapshotWithToken_DoesNotForwardTokensThroughRedirects(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect-target" {
			t.Error("authenticated fetch followed a redirect")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Header.Get("Authorization") != "Bearer test-sdk-token" {
			t.Error("initial request missing bearer credential")
		}
		http.Redirect(w, r, "/redirect-target", http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	client := server.Client()
	_, err := flagship.FetchSnapshotWithToken(context.Background(), client, server.URL, "e1", "test-sdk-token")
	var status *flagship.HTTPStatusError
	if !errors.As(err, &status) || status.StatusCode != http.StatusTemporaryRedirect || client.CheckRedirect != nil {
		t.Fatalf("authenticated redirect error = %v, want 307 without changing the shared HTTP client", err)
	}
}
