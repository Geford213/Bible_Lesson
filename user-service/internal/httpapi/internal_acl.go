package httpapi

import (
	"net/http"

	"github.com/Quantum103/Tele_arch/shared/pkg/servicehttp"
)

// userServiceInternalRoutes grants only the HTTP contracts consumed by each
// peer. It prevents a valid token for one bot from being used against another
// bot's notification or student-management operations.
func userServiceInternalRoutes() []servicehttp.InternalServiceRoute {
	routes := []servicehttp.InternalServiceRoute{}
	add := func(caller, method, pattern string) {
		routes = append(routes, servicehttp.InternalServiceRoute{Caller: caller, Method: method, Pattern: pattern})
	}
	// Lessons Service: identity lookups and curator authorization/aggregation.
	for _, p := range []string{
		"/internal/v1/users/students/{studentID}",
		"/internal/v1/users/students/by-telegram-id/{telegramID}",
		"/internal/v1/users/students/{studentID}/learning-context",
	} { add("lessons", http.MethodGet, p) }
	add("lessons", http.MethodPost, "/internal/v1/users/students/{studentID}/curator-assignment/ensure")
	add("lessons", http.MethodGet, "/internal/v1/users/curators/{staffID}/students")
	add("lessons", http.MethodPost, "/internal/v1/users/curators/{staffID}/students/{studentID}/learning-access/validate")
	add("lessons", http.MethodPost, "/internal/v1/users/curators/{staffID}/students/{studentID}/review-access/validate")
	add("lessons", http.MethodPost, "/internal/v1/users/students/{studentID}/conversations/curator-review")
	add("lessons", http.MethodGet, "/internal/v1/users/staff/{staffID}/dashboard/identity-statistics")
	add("lessons", http.MethodPost, "/internal/v1/users/notifications/lesson-completed")

	// Student-facing Telegram bot: registration, referrals, learning-mode and
	// conversation delivery. It is intentionally not allowed to use staff APIs.
	for _, p := range []string{
		"/internal/v1/users/students/telegram/{telegramID}",
		"/internal/v1/users/students/by-telegram-id/{telegramID}",
	} { add("lessons_bot", http.MethodGet, p) }
	add("lessons_bot", http.MethodPost, "/internal/v1/users/students/ensure")
	add("lessons_bot", http.MethodGet, "/internal/v1/users/students/{studentID}")
	add("lessons_bot", http.MethodGet, "/internal/v1/users/students/{studentID}/profile")
	add("lessons_bot", http.MethodGet, "/internal/v1/users/students/{studentID}/learning-context")
	add("lessons_bot", http.MethodPost, "/internal/v1/users/students/{studentID}/curator/ensure")
	add("lessons_bot", http.MethodPost, "/internal/v1/users/students/referrals/redeem")
	add("lessons_bot", http.MethodPost, "/internal/v1/users/students/referrals/lesson-redeem")
	add("lessons_bot", http.MethodGet, "/internal/v1/users/students/{studentID}/course-mode-policy")
	add("lessons_bot", http.MethodGet, "/internal/v1/users/students/{studentID}/curator-assignment")
	add("lessons_bot", http.MethodGet, "/internal/v1/users/students/{studentID}/conversation")
	add("lessons_bot", http.MethodGet, "/internal/v1/users/students/{studentID}/conversation/messages")
	add("lessons_bot", http.MethodPost, "/internal/v1/users/students/{studentID}/conversation/messages")
	add("lessons_bot", http.MethodGet, "/internal/v1/users/students/{studentID}/interaction-mode")
	add("lessons_bot", http.MethodPatch, "/internal/v1/users/students/{studentID}/interaction-mode")
	add("lessons_bot", http.MethodPost, "/internal/v1/users/students/{studentID}/conversations/{conversationID}/read")
	for _, action := range []string{"claim", "complete", "release"} {
		add("lessons_bot", http.MethodPost, "/internal/v1/users/telegram/update-receipts/"+action)
	}
	add("lessons_bot", http.MethodPost, "/internal/v1/users/conversation-deliveries/student/claim")
	for _, action := range []string{"authorize", "sent", "retry", "failed", "cancelled", "defer"} {
		add("lessons_bot", http.MethodPost, "/internal/v1/users/conversation-deliveries/student/{deliveryID}/"+action)
	}

	// Notifications Bot: staff Telegram/preferences and outbox worker APIs.
	add("notifications_bot", http.MethodGet, "/internal/v1/users/staff/telegram/{telegramID}")
	add("notifications_bot", http.MethodPost, "/internal/v1/users/staff/telegram/bind")
	add("notifications_bot", http.MethodGet, "/internal/v1/users/staff/{staffID}/notifications/preferences")
	add("notifications_bot", http.MethodPut, "/internal/v1/users/staff/{staffID}/notifications/preferences")
	add("notifications_bot", http.MethodGet, "/internal/v1/users/staff/{staffID}/notifications")
	add("notifications_bot", http.MethodGet, "/internal/v1/users/staff/{staffID}/notifications/unread-reminder-interval")
	add("notifications_bot", http.MethodPut, "/internal/v1/users/staff/{staffID}/notifications/unread-reminder-interval")
	add("notifications_bot", http.MethodPost, "/internal/v1/users/staff/{staffID}/notifications/restore")
	for _, action := range []string{"claim", "complete", "release"} {
		add("notifications_bot", http.MethodPost, "/internal/v1/users/telegram/update-receipts/"+action)
	}
	add("notifications_bot", http.MethodPost, "/internal/v1/users/staff/event-notifications/claim")
	for _, action := range []string{"authorize", "complete", "fail"} {
		add("notifications_bot", http.MethodPost, "/internal/v1/users/staff/event-notifications/{eventID}/"+action)
	}
	add("notifications_bot", http.MethodPost, "/internal/v1/users/conversations/delivery-outbox/claim")
	for _, action := range []string{"authorize", "complete", "fail"} {
		add("notifications_bot", http.MethodPost, "/internal/v1/users/conversations/delivery-outbox/{deliveryID}/"+action)
	}
	return routes
}
