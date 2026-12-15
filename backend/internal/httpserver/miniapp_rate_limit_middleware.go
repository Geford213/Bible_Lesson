package httpserver

import (
	"net/http"
	"strings"
	"time"
)

const (
	miniAppRateLimitWindow               = time.Minute
	miniAppReadLimitPerMinute            = 120
	miniAppWriteLimitPerMinute           = 30
	miniAppConversationWriteLimitMinute  = 10
	miniAppSessionExchangeLimitPerMinute = 5
)

// NewMiniAppRequestRateLimitMiddleware applies a Telegram-user limit to Mini App
// API requests. The verified Telegram ID is used as the key; client-supplied IDs
// are never accepted. Requests with invalid initData continue to the normal
// Mini App handler, which returns the usual authentication error.
func NewMiniAppRequestRateLimitMiddleware(
	next http.Handler,
	botToken string,
	limiter MiniAppRequestRateLimiter,
) http.Handler {
	if next == nil {
		next = http.NotFoundHandler()
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/v1/miniapp/") {
			next.ServeHTTP(w, r)
			return
		}

		var user telegramWebAppUser
		if sessionUser, authenticated := miniAppSessionUserFromRequest(r); authenticated {
			user = sessionUser
		} else {
			var err error
			user, err = validateTelegramWebAppInitData(
				r.Header.Get(miniAppInitDataHeader), botToken, time.Now(),
			)
			if err != nil {
				next.ServeHTTP(w, r)
				return
			}
		}
		if limiter == nil {
			setNoStoreHeaders(w)
			writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "rate_limiter_unavailable"})
			return
		}

		scope, limit := miniAppRatePolicy(r.Method, r.URL.Path)
		allowed, retryAfter, err := limiter.Allow(
			r.Context(), user.ID, scope, limit, miniAppRateLimitWindow,
		)
		if err != nil {
			setNoStoreHeaders(w)
			writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "rate_limiter_unavailable"})
			return
		}
		if !allowed {
			setNoStoreHeaders(w)
			w.Header().Set("Retry-After", formatRetryAfter(retryAfter))
			writeJSON(w, http.StatusTooManyRequests, apiErrorResponse{Error: "rate_limited"})
			return
		}

		next.ServeHTTP(w, r)
	})
}

func miniAppRatePolicy(method, path string) (string, int) {
	if method == http.MethodPost && path == "/api/v1/miniapp/auth/session" {
		return "session-exchange", miniAppSessionExchangeLimitPerMinute
	}
	if method == http.MethodPost && path == "/api/v1/miniapp/conversation/messages" {
		return "conversation-write", miniAppConversationWriteLimitMinute
	}
	if method == http.MethodGet || method == http.MethodHead {
		return "read", miniAppReadLimitPerMinute
	}
	return "write", miniAppWriteLimitPerMinute
}
