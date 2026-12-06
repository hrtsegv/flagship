package httpapi

import (
	"net/http"
	"strconv"
	"time"

	"github.com/hrtsegv/flagship/internal/domain"
)

type flagChangeResponse struct {
	ConfigVersion int           `json:"config_version"`
	Operation     string        `json:"operation"`
	Actor         string        `json:"actor"`
	ChangedAt     time.Time     `json:"changed_at"`
	RollbackOf    *int          `json:"rollback_of,omitempty"`
	Before        *flagResponse `json:"before"`
	After         *flagResponse `json:"after"`
}

func toFlagChangeResponse(change domain.FlagChange) flagChangeResponse {
	resp := flagChangeResponse{
		ConfigVersion: change.ConfigVersion,
		Operation:     string(change.ConfigEvent().Type),
		Actor:         change.Actor,
		ChangedAt:     change.ChangedAt,
		RollbackOf:    change.RollbackOf,
	}
	if change.RollbackOf != nil {
		resp.Operation = "rollback"
	}
	if change.Before != nil {
		before := toFlagResponse(*change.Before)
		resp.Before = &before
	}
	if change.After != nil {
		after := toFlagResponse(*change.After)
		resp.After = &after
	}
	return resp
}

func (h *flagHandler) history(w http.ResponseWriter, r *http.Request) {
	var beforeVersion int64
	if raw := r.URL.Query().Get("before_version"); raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 32)
		if err != nil || parsed <= 0 {
			writeErrorResponse(w, http.StatusBadRequest, "validation_error", "before_version must be a positive configuration version.")
			return
		}
		beforeVersion = parsed
	}
	changes, err := h.svc.History(r.Context(), r.PathValue("flagID"), int(beforeVersion))
	if err != nil {
		writeError(w, err)
		return
	}
	resp := make([]flagChangeResponse, 0, len(changes))
	for _, change := range changes {
		resp = append(resp, toFlagChangeResponse(change))
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *flagHandler) rollback(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ConfigVersion int32 `json:"config_version"`
	}
	if !decodeRequest(w, r, &req) {
		return
	}
	change, err := h.svc.Rollback(r.Context(), r.PathValue("flagID"), int(req.ConfigVersion))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toFlagChangeResponse(change))
}
