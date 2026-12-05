package flagship

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// HTTPStatusError reports a non-success response from a snapshot or stream
// request. Use errors.As to inspect the status when Sync stops.
type HTTPStatusError struct {
	StatusCode int
}

func (e *HTTPStatusError) Error() string {
	return fmt.Sprintf("unexpected HTTP status %d", e.StatusCode)
}

func syncHTTPClient(client *http.Client, token string) (*http.Client, error) {
	if client == nil {
		client = http.DefaultClient
	}
	if token == "" {
		return client, nil
	}
	const alphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-._~+/="
	for _, ch := range token {
		if !strings.ContainsRune(alphabet, ch) {
			return nil, errors.New("flagship: invalid bearer token characters")
		}
	}
	// Use the caller's transport and settings without forwarding the
	// credential to a redirect target or mutating a shared HTTP client.
	clone := *client
	clone.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &clone, nil
}

func terminalSyncError(err error) bool {
	if errors.Is(err, ErrWrongEnvironment) {
		return true
	}
	var status *HTTPStatusError
	if !errors.As(err, &status) {
		return false
	}
	switch status.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
		return true
	default:
		return status.StatusCode/100 == 3
	}
}
