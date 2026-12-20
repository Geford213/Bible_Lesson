package httpserver

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

type staffReferralLinkResponse struct {
	Code            string `json:"code"`
	URL             string `json:"url,omitempty"`
	CuratorOnlyCode string `json:"curator_only_code"`
	CuratorOnlyURL  string `json:"curator_only_url,omitempty"`
}

func (h handlers) staffReferralLink(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	identity := staffIdentityFromRequest(r)
	referral, err := h.staffReferral.GetReferralCode(r.Context(), identity.StaffID)
	if err != nil {
		h.writeAPIError(w, err, "прочитать реферальный код куратора")
		return
	}
	h.writeStaffReferralLinkResponse(w, r, identity.StaffID, referral)
}

func (h handlers) staffCreateReferralLink(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	identity := staffIdentityFromRequest(r)
	referral, err := h.staffReferral.GetOrCreateReferralCode(r.Context(), identity.StaffID)
	if err != nil {
		h.writeAPIError(w, err, "создать реферальный код куратора")
		return
	}
	h.writeStaffReferralLinkResponse(w, r, identity.StaffID, referral)
}

type createStaffLessonReferralLinkRequest struct {
	CourseID int64 `json:"course_id"`
	LessonID int64 `json:"lesson_id"`
}

type staffLessonReferralLinkResponse struct {
	Code        string `json:"code"`
	URL         string `json:"url,omitempty"`
	CourseID    int64  `json:"course_id"`
	CourseTitle string `json:"course_title"`
	LessonID    int64  `json:"lesson_id"`
	LessonTitle string `json:"lesson_title"`
}

func (h handlers) staffCreateLessonReferralLink(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	var request createStaffLessonReferralLinkRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
	if err := decoder.Decode(&request); err != nil {
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_request"})
		return
	}
	if request.CourseID <= 0 || request.LessonID <= 0 {
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_request"})
		return
	}

	identity := staffIdentityFromRequest(r)
	referral, err := h.staffReferral.CreateLessonReferralLink(
		r.Context(), identity.StaffID, request.CourseID, request.LessonID,
	)
	if err != nil {
		h.writeAPIError(w, err, "создать приглашение на конкретный урок")
		return
	}

	response := staffLessonReferralLinkResponse{
		Code: referral.Code, CourseID: referral.CourseID, CourseTitle: referral.CourseTitle,
		LessonID: referral.LessonID, LessonTitle: referral.LessonTitle,
	}
	if h.botUsernameProvider != nil {
		username, usernameErr := h.botUsernameProvider.GetBotUsername(r.Context())
		if usernameErr != nil {
			h.logger.Warn("не удалось получить username Telegram-бота для приглашения на урок",
				"staff_id", identity.StaffID, "error", usernameErr)
		} else {
			username = strings.TrimPrefix(strings.TrimSpace(username), "@")
			if validTelegramBotUsername(username) && validTelegramStartParameter(referral.Code) {
				response.URL = "https://t.me/" + username + "?start=" + url.QueryEscape(referral.Code)
			} else {
				h.logger.Warn("не удалось сформировать Telegram deep link для приглашения на урок",
					"staff_id", identity.StaffID)
			}
		}
	}
	writeJSON(w, http.StatusOK, response)
}

func (h handlers) writeStaffReferralLinkResponse(
	w http.ResponseWriter,
	r *http.Request,
	staffID int64,
	referral domain.StaffReferralCode,
) {
	response := staffReferralLinkResponse{Code: referral.Code, CuratorOnlyCode: referral.CuratorOnlyCode}
	if h.botUsernameProvider != nil {
		username, usernameErr := h.botUsernameProvider.GetBotUsername(r.Context())
		if usernameErr != nil {
			h.logger.Warn("не удалось получить username Telegram-бота для реферальной ссылки", "staff_id", staffID, "error", usernameErr)
		} else {
			username = strings.TrimPrefix(strings.TrimSpace(username), "@")
			if !validTelegramBotUsername(username) {
				h.logger.Warn("Telegram Bot API вернул некорректный username", "staff_id", staffID)
			} else {
				if validTelegramStartParameter(referral.Code) {
					response.URL = "https://t.me/" + username + "?start=" + url.QueryEscape(referral.Code)
				} else {
					h.logger.Warn("реферальный код с выбором режима не соответствует ограничениям Telegram deep link", "staff_id", staffID)
				}
				if validTelegramStartParameter(referral.CuratorOnlyCode) {
					response.CuratorOnlyURL = "https://t.me/" + username + "?start=" + url.QueryEscape(referral.CuratorOnlyCode)
				} else {
					h.logger.Warn("кураторский реферальный код не соответствует ограничениям Telegram deep link", "staff_id", staffID)
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, response)
}

func validTelegramStartParameter(parameter string) bool {
	if len(parameter) == 0 || len(parameter) > 64 {
		return false
	}
	for _, char := range parameter {
		if (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') ||
			(char >= '0' && char <= '9') || char == '_' || char == '-' {
			continue
		}
		return false
	}
	return true
}

func validTelegramBotUsername(username string) bool {
	if len(username) < 5 || len(username) > 32 {
		return false
	}
	for _, char := range username {
		if (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') ||
			(char >= '0' && char <= '9') || char == '_' {
			continue
		}
		return false
	}
	return true
}
