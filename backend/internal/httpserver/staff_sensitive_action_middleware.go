package httpserver

import (
	"net/http"
)

func (h handlers) staffSensitiveActionMiddleware(action string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		identity := staffIdentityFromRequest(r)
		if identity.StaffID <= 0 {
			writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
			return
		}
		if h.staffActionLimiter == nil {
			if h.logger != nil {
				h.logger.Error("ограничитель чувствительных действий сотрудников не настроен", "action", action)
			}
			writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
			return
		}
		retryAfter, allowed, err := h.staffActionLimiter.Allow(r.Context(), identity.StaffID, action)
		if err != nil {
			if h.logger != nil {
				h.logger.Error("не удалось проверить лимит чувствительного действия сотрудника",
					"staff_id", identity.StaffID,
					"action", action,
					"error", err,
				)
			}
			writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
			return
		}
		if !allowed {
			w.Header().Set("Retry-After", formatRetryAfter(retryAfter))
			writeJSON(w, http.StatusTooManyRequests, apiErrorResponse{Error: "rate_limited"})
			return
		}
		next.ServeHTTP(w, r)
	})
}
