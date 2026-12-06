package flagship_test

import (
	"context"
	"encoding/json"
	"errors"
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
		`{"key":"target","name":"Target","rollout_percent":50,"rules":[{"attribute":"plan","equals":"pro","enabled":true}]}`, 201)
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
	for _, percent := range []string{"-1", "101", "1.5", `"50"`, "false"} {
		mutate("PATCH", path, `{"rollout_percent":`+percent+`}`, 400)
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
	if !client.BoolForSubject("target", false, "bob", nil) || client.BoolForSubject("target", true, "alice", nil) ||
		!client.BoolForSubject("target", false, "alice", pro) || !client.BoolForSubject("missing", true, "bob", nil) {
		t.Fatal("snapshot lost rollout, rule precedence, or caller fallback")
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
	if !client.BoolForSubject("target", false, "bob", nil) {
		t.Fatal("rules-only patch cleared rollout")
	}
	waitForSubject := func(subject string, want bool) {
		t.Helper()
		for client.BoolForSubject("target", !want, subject, nil) != want {
			select {
			case err := <-done:
				t.Fatalf("sync stopped before rollout change: %v", err)
			case <-time.After(time.Millisecond):
			}
		}
	}
	mutate("PATCH", path, `{"enabled":true,"rollout_percent":0}`, 200)
	waitForSubject("bob", false)
	if !client.BoolForSubject("target", false, "", nil) || !client.BoolForSubject("target", false, "alice", pro) {
		t.Fatal("zero percent rollout overrode anonymous default or explicit rule")
	}
	mutate("PATCH", path, `{"rollout_percent":50}`, 200)
	waitForSubject("bob", true)
	if fetches.Load() != 1 {
		t.Fatalf("snapshot fetches = %d, expected updates over SSE", fetches.Load())
	}
	fresh, err := flagship.FetchSnapshotWithToken(ctx, server.Client(), server.URL, env, token)
	if err != nil {
		t.Fatal(err)
	}
	bootstrapped := flagship.NewClient(fresh)
	for _, subject := range []string{"alice", "bob", ""} {
		if got, want := client.BoolForSubject("target", false, subject, nil), bootstrapped.BoolForSubject("target", false, subject, nil); got != want {
			t.Fatalf("subject %q: stream = %t, fresh snapshot = %t", subject, got, want)
		}
	}
	mutate("PATCH", path, `{"rollout_percent":null}`, 200)
	waitForSubject("alice", true)
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("Sync() after cancellation = %v, want context.Canceled", err)
	}
}
