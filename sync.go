package flagship

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// SyncConfig configures Sync.
type SyncConfig struct {
	// HTTPClient is used for both the stream connection and any snapshot
	// fetches Sync performs. Defaults to http.DefaultClient if nil.
	HTTPClient *http.Client

	BaseURL       string
	EnvironmentID string

	// Token is the environment-scoped bearer credential for both snapshot
	// requests and the stream. Setting it disables redirect following.
	Token string

	// SnapshotTimeout bounds each bootstrap and recovery fetch, including
	// reading its body. Zero defaults to 10 seconds.
	SnapshotTimeout time.Duration

	// StreamConnectTimeout bounds the wait for stream response headers.
	// Zero defaults to 10 seconds.
	StreamConnectTimeout time.Duration

	// StreamIdleTimeout bounds each wait for a complete SSE frame, including
	// heartbeat comments. Zero defaults to 60 seconds.
	StreamIdleTimeout time.Duration

	// OnError, if set, is called with every transient error Sync recovers
	// from (a failed connection, a dropped stream, a failed gap-recovery
	// fetch) before it retries. It is never called for the final error
	// Sync returns. A nil OnError is a no-op: Sync still retries, it just
	// doesn't report why.
	OnError func(error)

	// MinBackoff and MaxBackoff bound the randomized exponential backoff
	// between reconnect attempts. They default to 500ms and 30s.
	MinBackoff time.Duration
	MaxBackoff time.Duration
}

// Sync is the SDK's side of the versioned push transport: it connects to
// the control plane's SSE stream, applies each ConfigEvent it receives to
// client via ApplyEvent, and recovers from any version gap by fetching a
// full snapshot, all without the caller managing any of that by hand.
// Most application code only needs Bool; Sync is what keeps the Snapshot
// behind it current.
//
// Sync blocks until ctx is canceled (or a permanent, non-retryable error
// occurs) and is meant to be run in its own goroutine:
//
//	go flagship.Sync(ctx, client, flagship.SyncConfig{
//	    BaseURL:       "http://localhost:8080",
//	    EnvironmentID: environmentID,
//	})
//
// Sync reads the stream in its caller's goroutine. Canceling ctx interrupts
// HTTP operations, and Sync returns ctx.Err(). Sync retries transient failures
// with jittered exponential backoff. It returns ErrWrongEnvironment when the
// stream points at a different environment from the installed snapshot. An
// HTTP 401, 403, 404, or redirect response ends Sync with an HTTPStatusError.
func Sync(ctx context.Context, client *Client, cfg SyncConfig) error {
	if client == nil {
		return errors.New("flagship: Sync requires a client")
	}
	environment, err := environmentURL(cfg.BaseURL, cfg.EnvironmentID)
	if err != nil {
		return err
	}
	configurationURL := environment.JoinPath("configuration").String()
	streamURL := environment.JoinPath("stream").String()

	if cfg.SnapshotTimeout < 0 || cfg.StreamConnectTimeout < 0 || cfg.StreamIdleTimeout < 0 {
		return errors.New("flagship: Sync timeouts must be nonnegative")
	}
	if cfg.SnapshotTimeout == 0 {
		cfg.SnapshotTimeout = defaultSnapshotTimeout
	}
	if cfg.StreamConnectTimeout == 0 {
		cfg.StreamConnectTimeout = 10 * time.Second
	}
	if cfg.StreamIdleTimeout == 0 {
		cfg.StreamIdleTimeout = time.Minute
	}

	cfg.HTTPClient, err = syncHTTPClient(cfg.HTTPClient, cfg.Token)
	if err != nil {
		return err
	}
	minBackoff := cfg.MinBackoff
	if minBackoff <= 0 {
		minBackoff = 500 * time.Millisecond
	}
	maxBackoff := cfg.MaxBackoff
	if maxBackoff <= 0 {
		maxBackoff = 30 * time.Second
	}

	attempt := 0
	for {
		if err := ctx.Err(); err != nil {
			return err
		}

		if client.snapshot.Load() == nil {
			snapshot, err := fetchSnapshot(ctx, cfg.HTTPClient, configurationURL, cfg.Token, cfg.SnapshotTimeout)
			if err != nil {
				if err := ctx.Err(); err != nil {
					return err
				}
				err = fmt.Errorf("flagship: bootstrap snapshot: %w", err)
				if terminalSyncError(err) {
					return err
				}
				notifySyncError(cfg.OnError, err)
				if !waitBackoff(ctx, backoffDuration(attempt, minBackoff, maxBackoff)) {
					return ctx.Err()
				}
				attempt++
				continue
			}
			client.UpdateSnapshot(snapshot)
		}

		connected := false
		err := connectAndStream(ctx, client, cfg, streamURL, configurationURL, func() { connected = true })
		if connected {
			attempt = 0
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if terminalSyncError(err) {
			return err
		}
		notifySyncError(cfg.OnError, err)
		if !waitBackoff(ctx, backoffDuration(attempt, minBackoff, maxBackoff)) {
			return ctx.Err()
		}
		attempt++
	}
}

func notifySyncError(onError func(error), err error) {
	if onError != nil && err != nil {
		onError(err)
	}
}

// connectAndStream opens one SSE connection, resuming from the client's
// current version via Last-Event-ID, and applies events until the stream
// ends or ctx is canceled. onConnected is called once the server has
// accepted the connection, so the caller can reset its backoff -- a
// stream that fails after being open for a while shouldn't be penalized
// the same as one that never connects at all.
func connectAndStream(ctx context.Context, client *Client, cfg SyncConfig, streamURL, configurationURL string, onConnected func()) error {
	sinceVersion := 0
	if current := client.snapshot.Load(); current != nil {
		sinceVersion = current.version
	}

	streamCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	req, err := http.NewRequestWithContext(streamCtx, http.MethodGet, streamURL, nil)
	if err != nil {
		return fmt.Errorf("flagship: building stream request: %w", err)
	}
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Last-Event-ID", strconv.Itoa(sinceVersion))
	if cfg.Token != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.Token)
	}

	// Cancel the stream request only while waiting for headers or a complete
	// frame. Reuse the timer only after successfully stopping it.
	timer := time.AfterFunc(cfg.StreamConnectTimeout, cancel)
	resp, err := cfg.HTTPClient.Do(req)
	if err == nil {
		defer func() {
			cancel()
			_ = resp.Body.Close()
		}()
	}
	if !timer.Stop() {
		return fmt.Errorf("flagship: waiting for stream headers: %w", context.DeadlineExceeded)
	}
	if err != nil {
		return fmt.Errorf("flagship: connecting to stream: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("flagship: connecting to stream: %w", &HTTPStatusError{StatusCode: resp.StatusCode})
	}
	onConnected()

	reader := bufio.NewReader(resp.Body)
	for {
		if err := streamCtx.Err(); err != nil {
			return err
		}
		timer.Reset(cfg.StreamIdleTimeout)
		frame, err := readSSEFrame(reader)
		if !timer.Stop() {
			return fmt.Errorf("flagship: waiting for an SSE frame: %w", context.DeadlineExceeded)
		}
		if err != nil {
			return fmt.Errorf("flagship: reading stream: %w", err)
		}
		if frame.event != "configuration.updated" && frame.event != "configuration.reset" {
			continue // heartbeat, comment, or an event type this SDK doesn't know about
		}

		var payload configEventPayload
		if err := json.Unmarshal([]byte(frame.data), &payload); err != nil {
			return fmt.Errorf("flagship: decoding stream event: %w", err)
		}
		if strings.TrimSpace(payload.Environment) == "" {
			return fmt.Errorf("flagship: stream event requires an environment: %w", ErrInvalidEvent)
		}
		if current := client.snapshot.Load(); current != nil && current.environment != payload.Environment {
			return ErrWrongEnvironment
		}
		if frame.event == "configuration.updated" {
			event, err := payload.mutation()
			if err == nil {
				_, err = client.ApplyEvent(event)
			}
			if err == nil {
				continue
			}
			if !errors.Is(err, ErrVersionGap) && !errors.Is(err, ErrInvalidEvent) {
				return err // includes ErrWrongEnvironment
			}
		}
		recovered, err := fetchSnapshot(streamCtx, cfg.HTTPClient, configurationURL, cfg.Token, cfg.SnapshotTimeout)
		if err != nil {
			return fmt.Errorf("flagship: recovering configuration: %w", err)
		}
		if recovered.environment != payload.Environment {
			return ErrWrongEnvironment
		}
		client.UpdateSnapshot(recovered)
		// Queued events at or below the recovered version are stale.
		// Sequential application resumes on this same connection once
		// the stream catches up to current+1.
	}
}

// configEventPayload mirrors the server's internal/httpapi.configEventPayload.
// The two aren't the same Go type on purpose: this is the wire contract as
// the SDK understands it, independent of the control plane's implementation.
type configEventPayload struct {
	Rules       json.RawMessage `json:"rules"`
	Rollout     json.RawMessage `json:"rollout_percent"`
	Environment string          `json:"environment"`
	Version     *int            `json:"version"`
	Type        string          `json:"type"`
	FlagKey     string          `json:"flag_key"`
	Enabled     *bool           `json:"enabled"`
}

func (p configEventPayload) mutation() (ConfigEvent, error) {
	eventType := ConfigEventType(p.Type)
	if p.Version == nil || *p.Version <= 0 || (eventType != EventFlagDeleted && p.Enabled == nil) {
		return ConfigEvent{}, ErrInvalidEvent
	}
	event := ConfigEvent{
		Environment: p.Environment,
		Version:     *p.Version,
		Type:        eventType,
		FlagKey:     p.FlagKey,
	}
	if len(p.Rules) > 0 {
		if err := json.Unmarshal(p.Rules, &event.Rules); err != nil {
			return ConfigEvent{}, ErrInvalidEvent
		}
	}
	if len(p.Rollout) > 0 {
		if err := json.Unmarshal(p.Rollout, &event.Rollout); err != nil {
			return ConfigEvent{}, ErrInvalidEvent
		}
	}
	if p.Enabled != nil {
		event.Enabled = *p.Enabled
	}
	return event, nil
}
