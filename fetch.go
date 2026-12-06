package flagship

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/hrtsegv/flagship/targeting"
)

const (
	defaultSnapshotTimeout = 10 * time.Second
	maxSnapshotBytes       = 32 << 20
)

type configurationPayload struct {
	Version     *int   `json:"version"`
	Environment string `json:"environment"`
	Flags       []struct {
		Key     string            `json:"key"`
		Rules   targeting.Rules   `json:"rules"`
		Rollout targeting.Rollout `json:"rollout_percent"`
		Enabled *bool             `json:"enabled"`
	} `json:"flags"`
}

// FetchSnapshot fetches an environment's current configuration from a
// running Flagship server and builds a Snapshot from it. httpClient may be
// nil, in which case http.DefaultClient is used. A fetch has a 10-second
// deadline and accepts up to 32 MiB of response body.
//
// This is the sync protocol's one authoritative source of full state: it's
// used both to bootstrap a Client and, when Client.ApplyEvent reports
// ErrVersionGap, to recover from one.
func FetchSnapshot(ctx context.Context, httpClient *http.Client, baseURL, environmentID string) (*Snapshot, error) {
	return fetchSnapshotFrom(ctx, httpClient, baseURL, environmentID, "")
}

// FetchSnapshotWithToken is FetchSnapshot with an explicit bearer token.
// Use an environment-scoped SDK token. Redirects are returned as errors.
func FetchSnapshotWithToken(ctx context.Context, httpClient *http.Client, baseURL, environmentID, token string) (*Snapshot, error) {
	if token == "" {
		return nil, errors.New("flagship: a bearer token is required")
	}
	return fetchSnapshotFrom(ctx, httpClient, baseURL, environmentID, token)
}

func fetchSnapshotFrom(ctx context.Context, httpClient *http.Client, baseURL, environmentID, token string) (*Snapshot, error) {
	environment, err := environmentURL(baseURL, environmentID)
	if err != nil {
		return nil, err
	}
	client, err := syncHTTPClient(httpClient, token)
	if err != nil {
		return nil, err
	}
	return fetchSnapshot(ctx, client, environment.JoinPath("configuration").String(), token, defaultSnapshotTimeout)
}

// environmentURL keeps a proxy path prefix and treats the environment ID as
// a single path segment.
func environmentURL(baseURL, environmentID string) (*url.URL, error) {
	base, err := url.Parse(baseURL)
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") || base.Hostname() == "" {
		return nil, errors.New("flagship: BaseURL must be an absolute HTTP or HTTPS URL")
	}
	if strings.TrimSpace(environmentID) == "" || environmentID == "." || environmentID == ".." {
		return nil, errors.New("flagship: a valid environment ID is required")
	}
	return base.JoinPath("api/v1/environments", url.PathEscape(environmentID)), nil
}

func fetchSnapshot(ctx context.Context, httpClient *http.Client, endpoint, token string, timeout time.Duration) (*Snapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("flagship: building configuration request: %w", err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("flagship: fetching configuration: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("flagship: fetching configuration: %w", &HTTPStatusError{StatusCode: resp.StatusCode})
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxSnapshotBytes+1))
	if err != nil {
		return nil, fmt.Errorf("flagship: reading configuration: %w", err)
	}
	if len(body) > maxSnapshotBytes {
		return nil, fmt.Errorf("flagship: configuration exceeds %d bytes", maxSnapshotBytes)
	}
	var payload configurationPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("flagship: decoding configuration: %w", err)
	}
	if payload.Version == nil || *payload.Version < 0 || strings.TrimSpace(payload.Environment) == "" || payload.Flags == nil {
		return nil, errors.New("flagship: configuration requires a nonnegative version, an environment, and a flags array")
	}

	flags := make([]Flag, 0, len(payload.Flags))
	keys := make(map[string]struct{}, len(payload.Flags))
	for _, f := range payload.Flags {
		if strings.TrimSpace(f.Key) == "" || f.Enabled == nil {
			return nil, errors.New("flagship: each configuration flag requires a key and a boolean value")
		}
		if _, exists := keys[f.Key]; exists {
			return nil, fmt.Errorf("flagship: configuration contains duplicate flag key %q", f.Key)
		}
		keys[f.Key] = struct{}{}
		flags = append(flags, Flag{Key: f.Key, Enabled: *f.Enabled, Rules: f.Rules, Rollout: f.Rollout})
	}

	return NewSnapshot(payload.Environment, *payload.Version, flags), nil
}
