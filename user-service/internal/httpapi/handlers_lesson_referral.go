package httpapi

import (
	"net/http"
	"net/url"
	"strings"

	models "github.com/Quantum103/Tele_arch/user-service/internal/models"
)

func (s *Server) staffCreateLessonReferralLink(w http.ResponseWriter, r *http.Request) {
	actorID, err := staffID(r)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var input struct {
		CourseID int64 `json:"course_id"`
		LessonID int64 `json:"lesson_id"`
	}
	if !decodeJSONRequest(w, r, &input, 4<<10) {
		return
	}
	referral, err := s.deps.Referrals.CreateLessonReferralLink(r.Context(), actorID, input.CourseID, input.LessonID)
	if err != nil {
		mapError(w, err)
		return
	}
	response := map[string]any{
		"code": referral.Code,
		"course_id": referral.CourseID,
		"course_title": referral.CourseTitle,
		"lesson_id": referral.LessonID,
		"lesson_title": referral.LessonTitle,
	}
	username := strings.TrimPrefix(strings.TrimSpace(s.deps.BotUsername), "@")
	if validBotUsername(username) && validTelegramStartParameter(referral.Code) {
		response["url"] = "https://t.me/" + username + "?start=" + url.QueryEscape(referral.Code)
	}
	writeJSON(w, http.StatusOK, response)
}

func validTelegramStartParameter(value string) bool {
	if value == "" || len(value) > 64 {
		return false
	}
	for _, char := range value {
		if (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') ||
			(char >= '0' && char <= '9') || char == '_' || char == '-' {
			continue
		}
		return false
	}
	return true
}

var _ = models.StaffLessonReferralLink{}
