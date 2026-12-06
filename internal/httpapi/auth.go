package httpapi

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/hrtsegv/flagship/internal/app"
	"github.com/hrtsegv/flagship/internal/domain"
)

type routeAccess int

const (
	adminAccess routeAccess = iota
	sdkReadAccess
	sdkStreamAccess
)

func requireAuth(auth *app.AuthService, access routeAccess, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if auth == nil {
			writeErrorResponse(w, http.StatusServiceUnavailable, "auth_unavailable", "Authentication is unavailable.")
			return
		}
		token := bearerToken(r)
		environmentID := ""
		if access != adminAccess {
			environmentID = r.PathValue("environmentID")
		}
		if access == sdkStreamAccess {
			ctx, release, err := auth.AuthorizeStream(r.Context(), token, environmentID)
			if err != nil {
				writeAuthError(w, token, err)
				return
			}
			defer release()
			next(w, r.WithContext(ctx))
			return
		}
		if err := auth.Authorize(r.Context(), token, environmentID); err != nil {
			writeAuthError(w, token, err)
			return
		}
		if access == adminAccess {
			r = r.WithContext(domain.WithOperator(r.Context()))
		}
		next(w, r)
	}
}

func bearerToken(r *http.Request) string {
	values := r.Header.Values("Authorization")
	if len(values) != 1 {
		return ""
	}
	scheme, token, ok := strings.Cut(values[0], " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return ""
	}
	return strings.TrimLeft(token, " ")
}

func writeAuthError(w http.ResponseWriter, token string, err error) {
	switch {
	case errors.Is(err, app.ErrUnauthenticated):
		challenge := `Bearer realm="flagship"`
		if token != "" {
			challenge += `, error="invalid_token"`
		}
		w.Header().Set("WWW-Authenticate", challenge)
		writeErrorResponse(w, http.StatusUnauthorized, "unauthenticated", "A valid bearer token is required.")
	case errors.Is(err, app.ErrForbidden):
		w.Header().Set("WWW-Authenticate", `Bearer realm="flagship", error="insufficient_scope"`)
		writeErrorResponse(w, http.StatusForbidden, "forbidden", "The credential does not grant access.")
	default:
		writeError(w, err)
	}
}

type sdkTokenHandler struct{ auth *app.AuthService }

type sdkTokenResponse struct {
	ID            string    `json:"id"`
	EnvironmentID string    `json:"environment_id"`
	Name          string    `json:"name"`
	CreatedAt     time.Time `json:"created_at"`
	Token         string    `json:"token,omitempty"`
}

func toSDKTokenResponse(token domain.SDKToken) sdkTokenResponse {
	return sdkTokenResponse{ID: token.ID, EnvironmentID: token.EnvironmentID, Name: token.Name, CreatedAt: token.CreatedAt}
}

func (h sdkTokenHandler) create(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if !decodeRequest(w, r, &req) {
		return
	}
	token, raw, err := h.auth.CreateSDKToken(r.Context(), r.PathValue("environmentID"), req.Name)
	if err != nil {
		writeError(w, err)
		return
	}
	resp := toSDKTokenResponse(token)
	resp.Token = raw
	writeJSON(w, http.StatusCreated, resp)
}

func (h sdkTokenHandler) list(w http.ResponseWriter, r *http.Request) {
	tokens, err := h.auth.ListSDKTokens(r.Context(), r.PathValue("environmentID"))
	if err != nil {
		writeError(w, err)
		return
	}
	resp := make([]sdkTokenResponse, 0, len(tokens))
	for _, token := range tokens {
		resp = append(resp, toSDKTokenResponse(token))
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h sdkTokenHandler) revoke(w http.ResponseWriter, r *http.Request) {
	if err := h.auth.RevokeSDKToken(r.Context(), r.PathValue("environmentID"), r.PathValue("tokenID")); err != nil {
		writeError(w, err)
		return
	}
	writeNoContent(w)
}
