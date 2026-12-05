package flagship_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	flagship "github.com/hrtsegv/flagship"
)

func TestTargetingSnapshotAndStream(t *testing.T) {
	original, _, _, env, token := newRealFlagshipServer(t)
	handler := original.Config.Handler
	original.Close()
	var fetches atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/configuration") {
			fetches.Add(1)
		}
		handler.ServeHTTP(w, r)
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	mutate := func(method, path, body string, status int) string {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, server.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+strings.Repeat("a", 64))
		resp, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != status {
			t.Fatalf("%s %s = %d, want %d", method, path, resp.StatusCode, status)
		}
		var result struct {
			ID string `json:"id"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
			t.Fatal(err)
		}
		return result.ID
	}
	id := mutate("POST", "/api/v1/environments/"+env+"/flags",
		`{"key":"target","name":"Target","rules":[{"attribute":"plan","equals":"pro","enabled":true}]}`, 201)
	path := "/api/v1/flags/" + id
	for _, rule := range []string{
		`{"attribute":"plan","equals":"pro"}`,
		`{"attribute":"plan","enabled":true}`,
		`{"attribute":" ","equals":"pro","enabled":true}`,
		`{"attribute":"plan","equals":1,"enabled":true}`,
		`{"attribute":"plan","equals":"pro","enabled":true,"operator":"unknown"}`,
	} {
		mutate("PATCH", path, `{"rules":[`+rule+`]}`, 400)
	}
	snap, err := flagship.FetchSnapshotWithToken(ctx, server.Client(), server.URL, env, token)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Version() != 2 {
		t.Fatalf("version = %d after invalid patches, want 2", snap.Version())
	}
	client := flagship.NewClient(snap)
	pro := map[string]string{"plan": "pro"}
	if client.Bool("target", true) || !client.BoolWithAttributes("target", false, pro) ||
		!client.BoolWithAttributes("missing", true, pro) {
		t.Fatal("snapshot evaluation lost targeted, default, or fallback value")
	}
	done := make(chan error, 1)
	go func() {
		done <- flagship.Sync(ctx, client, flagship.SyncConfig{BaseURL: server.URL, EnvironmentID: env, Token: token})
	}()
	mutate("PATCH", path, `{"rules":[]}`, 200)
	for client.BoolWithAttributes("target", true, pro) {
		select {
		case err := <-done:
			t.Fatalf("sync stopped before rule removal: %v", err)
		case <-time.After(time.Millisecond):
		}
	}
	mutate("PATCH", path, `{"rules":[{"attribute":"plan","equals":"pro","enabled":true}]}`, 200)
	for !client.BoolWithAttributes("target", false, pro) {
		select {
		case err := <-done:
			t.Fatalf("sync stopped before rule replacement: %v", err)
		case <-time.After(time.Millisecond):
		}
	}
	if fetches.Load() != 1 {
		t.Fatalf("snapshot fetches = %d, expected both updates over SSE", fetches.Load())
	}
	cancel()
	<-done
}
