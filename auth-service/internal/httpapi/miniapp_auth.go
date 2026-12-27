package httpapi

import (
	"errors"
	"net/http"
	"time"

	"github.com/Quantum103/Tele_arch/shared/pkg/servicehttp"
)

const (
	miniAppInitDataHeader     = "X-Telegram-Init-Data"
	miniAppMaxInitDataAge     = 10 * time.Minute
	miniAppFutureInitDataSkew = time.Minute
	miniAppMaxBodyBytes       = 16 << 10
)

type telegramWebAppUser struct {
	ID        int64  `json:"id"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Username  string `json:"username"`
}

// miniAppHandler keeps only the authentication dependencies from the original
// Mini App handler. Student, privacy, conversation, and learning APIs belong
// to their respective services and are not coupled to Auth Service.
type miniAppAuthDependencies struct {
	BotToken     string
	Sessions     MiniAppSessionStore
	RateLimiter  MiniAppRequestRateLimiter
	CookieSecure bool
}

type miniAppHandler struct {
	deps miniAppAuthDependencies
}

func registerMiniAppAuth(mux *http.ServeMux, h *Handler) {
	mini := &miniAppHandler{deps: miniAppAuthDependencies{
		BotToken: h.telegramBotToken, Sessions: h.miniAppSessions,
		RateLimiter: h.miniAppRateLimiter, CookieSecure: h.cookieSecure,
	}}
	mux.HandleFunc("POST /api/v1/miniapp/auth/session", mini.createSession)
	mux.HandleFunc("GET /api/v1/miniapp/auth/session", mini.checkSession)
	mux.HandleFunc("POST /api/v1/miniapp/auth/logout", mini.logoutSession)
	mux.Handle("POST /internal/v1/auth/miniapp/session/validate",
		servicehttp.RequireInternalServiceToken(h.internalTokens, []string{"user-service", "lessons"}, http.HandlerFunc(h.validateInternalMiniAppSession)))
	mux.Handle("POST /internal/v1/auth/miniapp/sessions/revoke-user",
		servicehttp.RequireInternalServiceToken(h.internalTokens, []string{"user-service"}, http.HandlerFunc(h.revokeInternalMiniAppSessions)))
}

func (h *Handler) internalServiceAuth(next http.Handler) http.Handler {
	return servicehttp.RequireInternalServiceToken(h.internalTokens, []string{"user-service"}, next)
}

type internalMiniAppSessionValidateRequest struct {
	SessionToken string `json:"session_token"`
	InitData     string `json:"init_data"`
}

type internalMiniAppUserResponse struct {
	TelegramID int64     `json:"telegram_id"`
	FirstName  string    `json:"first_name"`
	LastName   string    `json:"last_name"`
	Username   string    `json:"username"`
	ExpiresAt  time.Time `json:"expires_at"`
}

type internalMiniAppRevokeUserRequest struct {
	TelegramID int64 `json:"telegram_id"`
}

func (h *Handler) revokeInternalMiniAppSessions(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	if h.miniAppSessions == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "mini_app_unavailable"})
		return
	}
	bulkRevoker, ok := h.miniAppSessions.(MiniAppSessionBulkRevoker)
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "mini_app_unavailable"})
		return
	}
	if !requireJSON(w, r) {
		return
	}
	var input internalMiniAppRevokeUserRequest
	if err := decodeJSONBody(w, r, &input, maxStaffLoginBodyBytes); err != nil {
		writeDecodeError(w, err)
		return
	}
	if input.TelegramID <= 0 {
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_request"})
		return
	}
	if err := bulkRevoker.RevokeAllForTelegramUser(r.Context(), input.TelegramID); err != nil {
		h.logger.Error("failed to revoke Telegram Mini App sessions", "error", err)
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "mini_app_unavailable"})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) validateInternalMiniAppSession(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	if h.miniAppSessions == nil || h.telegramBotToken == "" {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "mini_app_unavailable"})
		return
	}
	if !requireJSON(w, r) {
		return
	}
	var input internalMiniAppSessionValidateRequest
	if err := decodeJSONBody(w, r, &input, maxStaffAdminBodyBytes); err != nil {
		writeDecodeError(w, err)
		return
	}
	if input.SessionToken == "" || len(input.SessionToken) > 128 ||
		input.InitData == "" || len(input.InitData) > 8<<10 {
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_request"})
		return
	}
	// Match the old session middleware: the signed Telegram identity is checked
	// on every private request and must be the same user bound to the cookie.
	user, _, err := parseAndVerifyTelegramWebAppInitData(input.InitData, h.telegramBotToken)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "telegram_auth_invalid"})
		return
	}
	identity, err := h.miniAppSessions.Authenticate(r.Context(), input.SessionToken)
	if errors.Is(err, ErrInvalidMiniAppSession) {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "telegram_auth_invalid"})
		return
	}
	if err != nil {
		h.logger.Error("Mini App session lookup failed", "error", err)
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "mini_app_unavailable"})
		return
	}
	if identity.User.ID <= 0 || identity.User.ID != user.ID ||
		identity.ExpiresAt.IsZero() || !identity.ExpiresAt.After(time.Now()) {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "telegram_auth_invalid"})
		return
	}
	writeJSON(w, http.StatusOK, internalMiniAppUserResponse{
		TelegramID: identity.User.ID, FirstName: identity.User.FirstName,
		LastName: identity.User.LastName, Username: identity.User.Username,
		ExpiresAt: identity.ExpiresAt,
	})
}
