package httpserver

import (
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
