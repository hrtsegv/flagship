package httpapi

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestAuth_SDKCredentialsAreReadOnlyAndScoped(t *testing.T) {
	h := newTestServer()
	project := createProject(t, h)
	env := createEnvironment(t, h, project.ID)
	other := decodeBody[environmentResponse](t, doRequest(t, h, http.MethodPost,
		"/api/v1/projects/"+project.ID+"/environments", createEnvironmentRequest{Key: "staging", Name: "Staging"}))
	flag := createFlag(t, h, env.ID)
	path := "/api/v1/environments/" + env.ID
	otherPath := "/api/v1/environments/" + other.ID
	tokensPath := path + "/sdk-tokens"

	issued := doRequest(t, h, http.MethodPost, tokensPath, map[string]string{"name": "checkout"})
	if issued.Code != http.StatusCreated || issued.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("issue status/cache policy = %d / %q", issued.Code, issued.Header().Get("Cache-Control"))
	}
	token := decodeBody[sdkTokenResponse](t, issued)
	if token.Token == "" || token.EnvironmentID != env.ID || token.Name != "checkout" {
		t.Fatal("credential response missing secret or metadata")
	}
	listed := decodeBody[[]sdkTokenResponse](t, doRequest(t, h, http.MethodGet, tokensPath, nil))
	if len(listed) != 1 || listed[0].ID != token.ID || listed[0].Token != "" {
		t.Fatal("list response must contain metadata only")
	}

	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/projects"},
		{http.MethodPost, "/api/v1/projects"},
		{http.MethodGet, "/api/v1/projects/" + project.ID + "/environments"},
		{http.MethodPost, "/api/v1/projects/" + project.ID + "/environments"},
		{http.MethodGet, path + "/flags"},
		{http.MethodPost, path + "/flags"},
		{http.MethodGet, "/api/v1/flags/" + flag.ID},
		{http.MethodPatch, "/api/v1/flags/" + flag.ID},
		{http.MethodDelete, "/api/v1/flags/" + flag.ID},
		{http.MethodGet, tokensPath},
		{http.MethodPost, tokensPath},
		{http.MethodDelete, tokensPath + "/" + token.ID},
		{http.MethodGet, otherPath + "/configuration"},
		{http.MethodGet, otherPath + "/stream"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized || !strings.HasPrefix(rec.Header().Get("WWW-Authenticate"), "Bearer ") {
			t.Errorf("anonymous %s %s = %d, want 401 and a Bearer challenge", tc.method, tc.path, rec.Code)
		}
		req.Header.Set("Authorization", "Bearer "+token.Token)
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("SDK %s %s = %d, want 403", tc.method, tc.path, rec.Code)
		}
	}

	// A revoke issued against a different environment must leave the grant intact.
	doRequest(t, h, http.MethodDelete, otherPath+"/sdk-tokens/"+token.ID, nil)
	req := httptest.NewRequest(http.MethodGet, path+"/configuration", nil)
	rec := httptest.NewRecorder()
	req.Header.Set("Authorization", "Bearer "+token.Token)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("scoped snapshot status = %d, want 200", rec.Code)
	}

	server := httptest.NewServer(h)
	defer server.Close()
	client := server.Client()
	client.Timeout = 3 * time.Second
	stream, err := http.NewRequest(http.MethodGet, server.URL+path+"/stream", nil)
	if err != nil {
		t.Fatal(err)
	}
	stream.Header.Set("Authorization", "Bearer "+token.Token)
	stream.Header.Set("Last-Event-ID", "1")
	resp, err := client.Do(stream)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("scoped stream status = %d, want 200", resp.StatusCode)
	}

	for range 2 {
		if rec := doRequest(t, h, http.MethodDelete, tokensPath+"/"+token.ID, nil); rec.Code != http.StatusNoContent {
			t.Fatalf("revoke status = %d, want 204", rec.Code)
		}
	}
	if body, err := io.ReadAll(resp.Body); err != nil || len(body) != 0 {
		t.Fatalf("revoked stream did not close cleanly: %d bytes, %v", len(body), err)
	}
	for _, endpoint := range []string{"/configuration", "/stream"} {
		req := httptest.NewRequest(http.MethodGet, path+endpoint, nil)
		req.Header.Set("Authorization", "Bearer "+token.Token)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("revoked credential on %s = %d, want 401", endpoint, rec.Code)
		}
	}
}

func TestAuth_RejectsQueryCredentialsAndDuplicateHeaders(t *testing.T) {
	h := newTestServer()
	for _, withHeaders := range []bool{false, true} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/projects?access_token="+testAdminToken, nil)
		if withHeaders {
			req.Header.Add("Authorization", "Bearer "+testAdminToken)
			req.Header.Add("Authorization", "Bearer "+testAdminToken)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("protected route status = %d, want 401", rec.Code)
		}
	}
}
