package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/hrtsegv/flagship/internal/app"
	"github.com/hrtsegv/flagship/internal/domain"
	"github.com/hrtsegv/flagship/targeting"
)

// streamHeartbeatInterval is comfortably longer than any request this
// server should ever take to complete, so it never fires during normal
// use or tests -- its only job is to keep the connection alive through
// intermediaries (proxies, load balancers) that time out idle streams.
const streamHeartbeatInterval = 20 * time.Second

// Renewed for each frame, so a healthy stream can live indefinitely while
// a peer that stops reading cannot hold the handler forever.
const streamWriteTimeout = 30 * time.Second

type flagHandler struct {
	svc     *app.FlagService
	metrics *serverMetrics
}

func (h *flagHandler) create(w http.ResponseWriter, r *http.Request) {
	environmentID := r.PathValue("environmentID")

	var req createFlagRequest
	if !decodeRequest(w, r, &req) {
		return
	}

	flag, err := h.svc.Create(r.Context(), environmentID, app.CreateFlagInput{
		Key:         req.Key,
		Name:        req.Name,
		Description: req.Description,
		Enabled:     req.Enabled,
		Rules:       req.Rules,
		Rollout:     req.Rollout,
	})
	if err != nil {
		writeError(w, err)
		return
	}

	writeJSON(w, http.StatusCreated, toFlagResponse(flag))
}

func (h *flagHandler) list(w http.ResponseWriter, r *http.Request) {
	environmentID := r.PathValue("environmentID")

	flags, err := h.svc.ListByEnvironment(r.Context(), environmentID)
	if err != nil {
		writeError(w, err)
		return
	}

	resp := make([]flagResponse, 0, len(flags))
	for _, f := range flags {
		resp = append(resp, toFlagResponse(f))
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *flagHandler) get(w http.ResponseWriter, r *http.Request) {
	flagID := r.PathValue("flagID")

	flag, err := h.svc.Get(r.Context(), flagID)
	if err != nil {
		writeError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, toFlagResponse(flag))
}

func (h *flagHandler) delete(w http.ResponseWriter, r *http.Request) {
	flagID := r.PathValue("flagID")

	if err := h.svc.Delete(r.Context(), flagID); err != nil {
		writeError(w, err)
		return
	}

	writeNoContent(w)
}

func (h *flagHandler) configuration(w http.ResponseWriter, r *http.Request) {
	environmentID := r.PathValue("environmentID")

	env, version, flags, err := h.svc.Snapshot(r.Context(), environmentID)
	if err != nil {
		writeError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, toConfigurationResponse(env, version, flags))
}

// stream serves a live, resumable feed of an environment's configuration
// events as Server-Sent Events. A client resuming after a disconnect
// sends its last-applied version as Last-Event-ID; the response replays
// whatever it missed (if the server can) before switching to live
// delivery, with no gap or duplicate at that handoff (see
// FlagService.Stream / FlagRepository.SubscribeFrom). If replay is
// unavailable, configuration.reset requests an immediate snapshot fetch
// before the client continues consuming the same live stream.
func (h *flagHandler) stream(w http.ResponseWriter, r *http.Request) {
	environmentID := r.PathValue("environmentID")
	ctx := r.Context()

	sinceVersion := 0
	if raw := r.Header.Get("Last-Event-ID"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 0 {
			writeErrorResponse(w, http.StatusBadRequest, "invalid_last_event_id", "Last-Event-ID must be a non-negative integer.")
			return
		}
		sinceVersion = parsed
	}

	sub, err := h.svc.Stream(ctx, environmentID, sinceVersion)
	if err != nil {
		if !errors.Is(err, domain.ErrNotFound) && ctx.Err() == nil {
			h.metrics.setupErrors.Add(1)
		}
		writeError(w, err)
		return
	}
	defer sub.Unsubscribe()
	if ctx.Err() != nil {
		return
	}

	if !supportsFlushing(w) {
		h.metrics.setupErrors.Add(1)
		writeErrorResponse(w, http.StatusInternalServerError, "internal_error", "Streaming is not supported.")
		return
	}

	h.metrics.activeStreams.Add(1)
	defer h.metrics.activeStreams.Add(-1)
	writeFailed := true
	defer func() {
		if writeFailed {
			h.metrics.writeErrors.Add(1)
		}
	}()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	if !writeStreamFrame(w, "") {
		return
	}

	if !sub.Replayable {
		h.metrics.resetStarts.Add(1)
		if ctx.Err() != nil {
			writeFailed = false
			return
		}
		data, err := json.Marshal(configurationResetPayload{Environment: sub.Environment.Key})
		if err != nil {
			return
		}
		if !writeStreamFrame(w, fmt.Sprintf("event: configuration.reset\ndata: %s\n\n", data)) {
			return
		}
	} else if len(sub.Events) > 0 {
		h.metrics.replayStarts.Add(1)
	} else {
		h.metrics.liveStarts.Add(1)
	}
	for _, e := range sub.Events {
		if ctx.Err() != nil {
			writeFailed = false
			return
		}
		if !writeConfigEvent(w, sub.Environment.Key, e) {
			return
		}
	}

	heartbeat := time.NewTicker(streamHeartbeatInterval)
	defer heartbeat.Stop()

	for {
		select {
		case <-ctx.Done():
			writeFailed = false
			return
		case e, ok := <-sub.Live:
			if !ok || ctx.Err() != nil {
				writeFailed = false
				return
			}
			if !writeConfigEvent(w, sub.Environment.Key, e) {
				return
			}
		case <-heartbeat.C:
			if ctx.Err() != nil {
				writeFailed = false
				return
			}
			if !writeStreamFrame(w, ": heartbeat\n\n") {
				return
			}
		}
	}
}

// ResponseController follows Unwrap for flushing and write deadlines. Check
// the same chain before committing SSE response headers.
func supportsFlushing(w http.ResponseWriter) bool {
	for {
		switch writer := w.(type) {
		case http.Flusher, interface{ FlushError() error }:
			return true
		case interface{ Unwrap() http.ResponseWriter }:
			w = writer.Unwrap()
		default:
			return false
		}
	}
}

// writeConfigEvent writes one SSE frame for e and reports whether the
// write succeeded. The event ID is the configuration version itself -- no
// separate ID is needed, and it's what a reconnecting client echoes back
// as Last-Event-ID to resume.
func writeConfigEvent(w http.ResponseWriter, environmentKey string, e domain.ConfigEvent) bool {
	data, err := json.Marshal(toConfigEventPayload(environmentKey, e))
	if err != nil {
		return false
	}
	return writeStreamFrame(w, fmt.Sprintf("id: %d\nevent: configuration.updated\ndata: %s\n\n", e.Version, data))
}

func writeStreamFrame(w http.ResponseWriter, frame string) bool {
	controller := http.NewResponseController(w)
	if err := controller.SetWriteDeadline(time.Now().Add(streamWriteTimeout)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return false
	}
	if _, err := fmt.Fprint(w, frame); err != nil {
		return false
	}
	return controller.Flush() == nil
}

func (h *flagHandler) update(w http.ResponseWriter, r *http.Request) {
	flagID := r.PathValue("flagID")

	var req updateFlagRequest
	if !decodeRequest(w, r, &req) {
		return
	}

	var rollout *targeting.Rollout
	if req.Rollout != nil {
		var value targeting.Rollout
		if err := json.Unmarshal(req.Rollout, &value); err != nil {
			writeErrorResponse(w, http.StatusBadRequest, "invalid_request_body", err.Error())
			return
		}
		rollout = &value
	}
	flag, err := h.svc.Update(r.Context(), flagID, domain.FlagPatch{
		Name:        req.Name,
		Description: req.Description,
		Enabled:     req.Enabled,
		Rules:       req.Rules,
		Rollout:     rollout,
	})
	if err != nil {
		writeError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, toFlagResponse(flag))
}
