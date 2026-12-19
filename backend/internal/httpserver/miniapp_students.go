package httpserver

import (
	"errors"
	"net/http"
	"strings"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

func (h *miniAppHandler) registerStudent(w http.ResponseWriter, r *http.Request) (domain.Student, bool) {
	setNoStoreHeaders(w)
	if h.deps.BotToken == "" || h.deps.Students == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "mini_app_unavailable"})
		return domain.Student{}, false
	}

	if h.deps.Sessions == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "mini_app_unavailable"})
		return domain.Student{}, false
	}
	user, authenticated := miniAppSessionUserFromRequest(r)
	if !authenticated {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "telegram_auth_invalid"})
		return domain.Student{}, false
	}

	displayName := strings.TrimSpace(strings.Join([]string{user.FirstName, user.LastName}, " "))
	if displayName == "" {
		displayName = "Ученик"
	}
	params := domain.EnsureStudentParams{TelegramID: user.ID, DisplayName: displayName}
	if username := strings.TrimSpace(user.Username); username != "" {
		params.TelegramUsername = &username
	}
	student, err := h.deps.Students.EnsureByTelegramID(r.Context(), params)
	if err != nil {
		writeMiniAppDomainError(w, err)
		return domain.Student{}, false
	}

	// Explicit registration provisions the student record and initial curator assignment.
	// Keep this behavior in sync with the Telegram /start flow.
	// A missing linked curator must not prevent AI-mode students from using the app.
	if err := h.deps.Students.EnsureCuratorAssigned(r.Context(), student.ID); err != nil &&
		!errors.Is(err, domain.ErrNoCurator) {
		writeMiniAppDomainError(w, err)
		return domain.Student{}, false
	}
	return student, true
}

func (h *miniAppHandler) ensureRegisteredStudent(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.registerStudent(w, r); !ok {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// getStudent читает существующего активного ученика по Telegram ID из проверенной Mini App-сессии.
func (h *miniAppHandler) getStudent(w http.ResponseWriter, r *http.Request) (domain.Student, bool) {
	return h.getStudentWithStatus(w, r, true)
}

// getStudentForPrivacy keeps the authenticated ownership check but allows an
// inactive account to export or erase its own data.
func (h *miniAppHandler) getStudentForPrivacy(w http.ResponseWriter, r *http.Request) (domain.Student, bool) {
	return h.getStudentWithStatus(w, r, false)
}

func (h *miniAppHandler) getStudentWithStatus(
	w http.ResponseWriter,
	r *http.Request,
	requireActive bool,
) (domain.Student, bool) {
	setNoStoreHeaders(w)
	if h.deps.BotToken == "" || h.deps.Students == nil || h.deps.Sessions == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "mini_app_unavailable"})
		return domain.Student{}, false
	}
	user, authenticated := miniAppSessionUserFromRequest(r)
	if !authenticated {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "telegram_auth_invalid"})
		return domain.Student{}, false
	}
	reader, ok := h.deps.Students.(MiniAppStudentReader)
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "mini_app_unavailable"})
		return domain.Student{}, false
	}
	student, err := reader.GetByTelegramID(r.Context(), user.ID)
	if err != nil {
		writeMiniAppDomainError(w, err)
		return domain.Student{}, false
	}
	if student.ID <= 0 || student.TelegramID != user.ID || (requireActive && student.AccountStatus != "active") {
		writeJSON(w, http.StatusForbidden, apiErrorResponse{Error: "invalid_state"})
		return domain.Student{}, false
	}
	return student, true
}

