package httpserver

import (
	"errors"
	"net/http"
	"strings"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

func (h *miniAppHandler) exportPersonalData(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	student, ok := h.getStudentForPrivacy(w, r)
	if !ok {
		return
	}
	privacy, ok := h.deps.Students.(MiniAppPersonalDataAPI)
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "personal_data_unavailable"})
		return
	}

	export, err := privacy.ExportPersonalData(r.Context(), student.ID)
	if errors.Is(err, domain.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, apiErrorResponse{Error: "student_not_found"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "personal_data_unavailable"})
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", "attachment; filename=\"bible-lesson-personal-data.json\"")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(export)
}

func (h *miniAppHandler) deletePersonalData(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	student, ok := h.getStudentForPrivacy(w, r)
	if !ok {
		return
	}
	privacy, ok := h.deps.Students.(MiniAppPersonalDataAPI)
	if !ok || h.deps.Sessions == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "personal_data_unavailable"})
		return
	}

	var input struct {
		Confirmation string `json:"confirmation"`
	}
	if !decodeMiniAppJSON(w, r, &input) {
		return
	}
	if strings.TrimSpace(input.Confirmation) != "DELETE" {
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "confirmation_required"})
		return
	}

	sessionCookie, err := r.Cookie(miniAppSessionCookieName)
	if err != nil || sessionCookie.Value == "" {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "telegram_auth_invalid"})
		return
	}
	// Revoke every indexed session for this Telegram account and explicitly
	// revoke the current cookie as well (it may predate the Redis session index).
	// If PostgreSQL subsequently fails, the user is logged out and can retry.
	revoker, ok := h.deps.Sessions.(MiniAppSessionBulkRevoker)
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "personal_data_unavailable"})
		return
	}
	if err := revoker.RevokeAllForTelegramUser(r.Context(), student.TelegramID); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "personal_data_unavailable"})
		return
	}
	if err := h.deps.Sessions.Revoke(r.Context(), sessionCookie.Value); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "personal_data_unavailable"})
		return
	}
	clearMiniAppSessionCookie(w, h.deps.CookieSecure)

	if err := privacy.DeletePersonalData(r.Context(), student.ID); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, apiErrorResponse{Error: "student_not_found"})
			return
		}
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "personal_data_unavailable"})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

