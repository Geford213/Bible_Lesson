package httpserver

import (
	"errors"
	"net/http"
	"strings"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	identityapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/api"
)

func writeMiniAppIdentityError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, identityapi.ErrNotFound):
		writeJSON(w, http.StatusNotFound, apiErrorResponse{Error: "not_found"})
	case errors.Is(err, identityapi.ErrInvalidInput):
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_request"})
	case errors.Is(err, identityapi.ErrConflict), errors.Is(err, identityapi.ErrInvalidState):
		writeJSON(w, http.StatusConflict, apiErrorResponse{Error: "invalid_state"})
	case errors.Is(err, identityapi.ErrRateLimited):
		writeJSON(w, http.StatusTooManyRequests, apiErrorResponse{Error: "rate_limited"})
	default:
		writeJSON(w, http.StatusInternalServerError, apiErrorResponse{Error: "internal_error"})
	}
}

func (h *miniAppHandler) registerStudent(w http.ResponseWriter, r *http.Request) (identityapi.StudentIdentity, bool) {
	setNoStoreHeaders(w)
	if h.deps.BotToken == "" || h.deps.Students == nil || h.deps.Sessions == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "mini_app_unavailable"})
		return identityapi.StudentIdentity{}, false
	}
	user, authenticated := miniAppSessionUserFromRequest(r)
	if !authenticated {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "telegram_auth_invalid"})
		return identityapi.StudentIdentity{}, false
	}

	displayName := strings.TrimSpace(strings.Join([]string{user.FirstName, user.LastName}, " "))
	if displayName == "" {
		displayName = "Ученик"
	}
	params := identityapi.EnsureStudentCommand{TelegramID: user.ID, DisplayName: displayName}
	if username := strings.TrimSpace(user.Username); username != "" {
		params.TelegramUsername = &username
	}
	student, err := h.deps.Students.EnsureByTelegramID(r.Context(), params)
	if err != nil {
		writeMiniAppIdentityError(w, err)
		return identityapi.StudentIdentity{}, false
	}

	// Mentorship owns automatic curator assignment; AI-mode access remains available without a curator.
	// A missing linked curator must not prevent AI-mode students from using the app.
	if h.deps.StudentAssignments != nil {
		if err := h.deps.StudentAssignments.EnsureCuratorAssigned(r.Context(), student.ID); err != nil &&
			!errors.Is(err, domain.ErrNoCurator) {
			writeMiniAppDomainError(w, err)
			return identityapi.StudentIdentity{}, false
		}
	}
	return student, true
}

func (h *miniAppHandler) ensureRegisteredStudent(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.registerStudent(w, r); !ok {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *miniAppHandler) getStudent(w http.ResponseWriter, r *http.Request) (identityapi.StudentIdentity, bool) {
	return h.getStudentWithStatus(w, r, true)
}

func (h *miniAppHandler) getStudentForPrivacy(w http.ResponseWriter, r *http.Request) (identityapi.StudentIdentity, bool) {
	return h.getStudentWithStatus(w, r, false)
}

func (h *miniAppHandler) getStudentWithStatus(
	w http.ResponseWriter,
	r *http.Request,
	requireActive bool,
) (identityapi.StudentIdentity, bool) {
	setNoStoreHeaders(w)
	if h.deps.BotToken == "" || h.deps.Students == nil || h.deps.Sessions == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "mini_app_unavailable"})
		return identityapi.StudentIdentity{}, false
	}
	user, authenticated := miniAppSessionUserFromRequest(r)
	if !authenticated {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "telegram_auth_invalid"})
		return identityapi.StudentIdentity{}, false
	}
	reader, ok := h.deps.Students.(MiniAppStudentReader)
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "mini_app_unavailable"})
		return identityapi.StudentIdentity{}, false
	}
	student, err := reader.GetByTelegramID(r.Context(), user.ID)
	if err != nil {
		writeMiniAppIdentityError(w, err)
		return identityapi.StudentIdentity{}, false
	}
	if student.ID <= 0 || student.TelegramID != user.ID || (requireActive && student.AccountStatus != "active") {
		writeJSON(w, http.StatusForbidden, apiErrorResponse{Error: "invalid_state"})
		return identityapi.StudentIdentity{}, false
	}
	return student, true
}
