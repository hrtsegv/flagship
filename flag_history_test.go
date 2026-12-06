package flagship_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	flagship "github.com/hrtsegv/flagship"
)

func TestRollbackReachesConnectedSDK(t *testing.T) {
	server, _, flag, environmentID, token := newRealFlagshipServer(t)
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	snapshot, err := flagship.FetchSnapshotWithToken(ctx, server.Client(), server.URL, environmentID, token)
	if err != nil {
		t.Fatal(err)
	}
	client := flagship.NewClient(snapshot)
	done := make(chan error, 1)
	go func() {
		done <- flagship.Sync(ctx, client, flagship.SyncConfig{BaseURL: server.URL, EnvironmentID: environmentID, Token: token})
	}()

	path := "/api/v1/flags/" + flag.ID
	adminToken := strings.Repeat("a", 64)
	request := func(method, suffix, body, credential string, status int, result any) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, server.URL+path+suffix, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+credential)
		resp, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != status {
			t.Fatalf("%s %s returned %d, want %d", method, suffix, resp.StatusCode, status)
		}
		if result != nil {
			if err := json.NewDecoder(resp.Body).Decode(result); err != nil {
				t.Fatal(err)
			}
		}
	}

	request("PATCH", "", `{"enabled":true,"name":"New name","rollout_percent":50}`, adminToken, 200, nil)
	waitForBool(t, client, flag.Key, false, true)
	request("GET", "/history", "", token, 403, nil)
	request("POST", "/rollback", `{"config_version":2}`, token, 403, nil)
	request("POST", "/rollback", `{}`, adminToken, 400, nil)
	request("POST", "/rollback", `{"config_version":100}`, adminToken, 404, nil)

	type historyState struct {
		Name           string `json:"name"`
		Version        int    `json:"version"`
		RolloutPercent *int   `json:"rollout_percent"`
	}
	type historyEntry struct {
		ConfigVersion int           `json:"config_version"`
		Operation     string        `json:"operation"`
		Actor         string        `json:"actor"`
		RollbackOf    int           `json:"rollback_of"`
		Before        *historyState `json:"before"`
		After         *historyState `json:"after"`
	}
	var entry historyEntry
	request("POST", "/rollback", `{"config_version":2}`, adminToken, 200, &entry)
	if entry.ConfigVersion != 3 || entry.RollbackOf != 2 || entry.Operation != "rollback" || entry.Actor != "operator" ||
		entry.Before == nil || entry.Before.Name != "New name" || entry.Before.RolloutPercent == nil ||
		*entry.Before.RolloutPercent != 50 || entry.After == nil || entry.After.Name != flag.Name ||
		entry.After.RolloutPercent != nil || entry.After.Version != 3 {
		t.Fatalf("unexpected rollback entry: %+v", entry)
	}
	waitForBool(t, client, flag.Key, true, false)
	var history []historyEntry
	request("GET", "/history?before_version=3", "", adminToken, 200, &history)
	if len(history) != 2 || history[0].ConfigVersion != 2 || history[0].Actor != "operator" ||
		history[1].ConfigVersion != 1 || history[1].Before != nil {
		t.Fatalf("unexpected audit history: %+v", history)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("Sync() after cancellation = %v, want context.Canceled", err)
	}
}
