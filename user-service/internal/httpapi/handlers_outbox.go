package httpapi

import (
	"net/http"
	"strconv"
	"strings"
	"time"

)

type outboxLeaseRequest struct {
	LeaseToken string `json:"lease_token"`
}

type outboxCompletionRequest struct {
	LeaseToken    string     `json:"lease_token"`
	Outcome       string     `json:"outcome"`
	NextAttemptAt *time.Time `json:"next_attempt_at,omitempty"`
}

type outboxFailureRequest struct {
	LeaseToken        string `json:"lease_token"`
	ErrorCode         string `json:"error_code"`
	Permanent         bool   `json:"permanent"`
	RetryAfterSeconds int64  `json:"retry_after_seconds"`
}

func outboxAttempt(token string) (int, bool) {
	attempt, err := strconv.Atoi(strings.TrimSpace(token))
	return attempt, err == nil && attempt > 0
}

func (s *Server) internalEventOutboxClaim(w http.ResponseWriter, r *http.Request) {
	if s.deps.NotificationEvents == nil {
		writeError(w, http.StatusServiceUnavailable, "notification_event_storage_unavailable")
		return
	}
	var input struct {
		WorkerID     string `json:"worker_id"`
		LeaseSeconds int64  `json:"lease_seconds"`
	}
	if !decodeJSONRequest(w, r, &input, 4<<10) {
		return
	}
	if strings.TrimSpace(input.WorkerID) == "" || len(input.WorkerID) > 128 {
		writeError(w, http.StatusBadRequest, "invalid_worker_id")
		return
	}
	if input.LeaseSeconds < 1 || input.LeaseSeconds > 900 {
		input.LeaseSeconds = 120
	}
	delivery, err := s.deps.NotificationEvents.ClaimDueStaffEventNotification(
		r.Context(), time.Duration(input.LeaseSeconds)*time.Second,
	)
	if err != nil {
		mapError(w, err)
		return
	}
	if delivery.ID <= 0 || delivery.AttemptCount <= 0 {
		writeError(w, http.StatusInternalServerError, "invalid_outbox_claim")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"delivery":    delivery,
		"lease_token": strconv.Itoa(delivery.AttemptCount),
	})
}

func (s *Server) internalEventAuthorize(w http.ResponseWriter, r *http.Request) {
	if s.deps.NotificationEvents == nil {
		writeError(w, http.StatusServiceUnavailable, "notification_event_storage_unavailable")
		return
	}
	id, err := idParam(r, "eventID")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_event_id")
		return
	}
	var input outboxLeaseRequest
	if !decodeJSONRequest(w, r, &input, 2<<10) {
		return
	}
	attempt, ok := outboxAttempt(input.LeaseToken)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_lease_token")
		return
	}
	authorization, err := s.deps.NotificationEvents.AuthorizeStaffEventNotification(r.Context(), id, attempt)
	if err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, authorization)
}

func (s *Server) internalEventComplete(w http.ResponseWriter, r *http.Request) {
	if s.deps.NotificationEvents == nil {
		writeError(w, http.StatusServiceUnavailable, "notification_event_storage_unavailable")
		return
	}
	id, err := idParam(r, "eventID")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_event_id")
		return
	}
	var input outboxCompletionRequest
	if !decodeJSONRequest(w, r, &input, 4<<10) {
		return
	}
	attempt, ok := outboxAttempt(input.LeaseToken)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_lease_token")
		return
	}
	switch input.Outcome {
	case "sent":
		err = s.deps.NotificationEvents.MarkStaffEventNotificationSent(r.Context(), id, attempt)
	case "cancelled":
		err = s.deps.NotificationEvents.MarkStaffEventNotificationCancelled(r.Context(), id, attempt)
	case "deferred":
		if input.NextAttemptAt == nil || input.NextAttemptAt.IsZero() {
			writeError(w, http.StatusBadRequest, "next_attempt_at_required")
			return
		}
		err = s.deps.NotificationEvents.DeferStaffEventNotification(r.Context(), id, input.NextAttemptAt.UTC(), attempt)
	default:
		writeError(w, http.StatusBadRequest, "invalid_outcome")
		return
	}
	if err != nil {
		mapError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) internalEventFail(w http.ResponseWriter, r *http.Request) {
	if s.deps.NotificationEvents == nil {
		writeError(w, http.StatusServiceUnavailable, "notification_event_storage_unavailable")
		return
	}
	id, err := idParam(r, "eventID")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_event_id")
		return
	}
	var input outboxFailureRequest
	if !decodeJSONRequest(w, r, &input, 4<<10) {
		return
	}
	attempt, ok := outboxAttempt(input.LeaseToken)
	code := strings.TrimSpace(input.ErrorCode)
	if !ok || code == "" || len(code) > 120 {
		writeError(w, http.StatusBadRequest, "invalid_failure")
		return
	}
	if input.Permanent {
		err = s.deps.NotificationEvents.MarkStaffEventNotificationFailed(r.Context(), id, code, attempt)
	} else {
		if input.RetryAfterSeconds < 1 {
			input.RetryAfterSeconds = 1
		}
		if input.RetryAfterSeconds > 86400 {
			input.RetryAfterSeconds = 86400
		}
		err = s.deps.NotificationEvents.ScheduleStaffEventNotificationRetry(
			r.Context(), id, code, time.Duration(input.RetryAfterSeconds)*time.Second, attempt,
		)
	}
	if err != nil {
		mapError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) internalConversationDeliveryClaim(w http.ResponseWriter, r *http.Request) {
	if s.deps.ConversationDeliveries == nil {
		writeError(w, http.StatusServiceUnavailable, "conversation_delivery_storage_unavailable")
		return
	}
	var input struct {
		WorkerID     string   `json:"worker_id"`
		LeaseSeconds int64    `json:"lease_seconds"`
		Channels     []string `json:"channels"`
	}
	if !decodeJSONRequest(w, r, &input, 8<<10) {
		return
	}
	if strings.TrimSpace(input.WorkerID) == "" || len(input.WorkerID) > 128 || len(input.Channels) == 0 || len(input.Channels) > 16 {
		writeError(w, http.StatusBadRequest, "invalid_claim")
		return
	}
	if input.LeaseSeconds < 1 || input.LeaseSeconds > 900 {
		input.LeaseSeconds = 120
	}
	delivery, err := s.deps.ConversationDeliveries.ClaimDueDelivery(
		r.Context(), time.Duration(input.LeaseSeconds)*time.Second, input.Channels...,
	)
	if err != nil {
		mapError(w, err)
		return
	}
	if delivery.ID <= 0 || delivery.AttemptCount <= 0 {
		writeError(w, http.StatusInternalServerError, "invalid_outbox_claim")
		return
	}
	delivery.WaitedForSeconds = int64(delivery.WaitedFor.Seconds())
	writeJSON(w, http.StatusOK, map[string]any{
		"delivery":    delivery,
		"lease_token": strconv.Itoa(delivery.AttemptCount),
	})
}

func (s *Server) internalConversationDeliveryAuthorize(w http.ResponseWriter, r *http.Request) {
	if s.deps.ConversationDeliveries == nil {
		writeError(w, http.StatusServiceUnavailable, "conversation_delivery_storage_unavailable")
		return
	}
	id, err := idParam(r, "deliveryID")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_delivery_id")
		return
	}
	var input outboxLeaseRequest
	if !decodeJSONRequest(w, r, &input, 2<<10) {
		return
	}
	attempt, ok := outboxAttempt(input.LeaseToken)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_lease_token")
		return
	}
	authorization, err := s.deps.ConversationDeliveries.AuthorizeDelivery(r.Context(), id, attempt)
	if err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, authorization)
}

func (s *Server) internalConversationDeliveryComplete(w http.ResponseWriter, r *http.Request) {
	if s.deps.ConversationDeliveries == nil {
		writeError(w, http.StatusServiceUnavailable, "conversation_delivery_storage_unavailable")
		return
	}
	id, err := idParam(r, "deliveryID")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_delivery_id")
		return
	}
	var input outboxCompletionRequest
	if !decodeJSONRequest(w, r, &input, 4<<10) {
		return
	}
	attempt, ok := outboxAttempt(input.LeaseToken)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_lease_token")
		return
	}
	switch input.Outcome {
	case "sent":
		err = s.deps.ConversationDeliveries.MarkDeliverySent(r.Context(), id, attempt)
	case "cancelled":
		err = s.deps.ConversationDeliveries.MarkDeliveryCancelled(r.Context(), id, attempt)
	case "deferred":
		if input.NextAttemptAt == nil || input.NextAttemptAt.IsZero() {
			writeError(w, http.StatusBadRequest, "next_attempt_at_required")
			return
		}
		err = s.deps.ConversationDeliveries.DeferDelivery(r.Context(), id, input.NextAttemptAt.UTC(), attempt)
	default:
		writeError(w, http.StatusBadRequest, "invalid_outcome")
		return
	}
	if err != nil {
		mapError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) internalConversationDeliveryFail(w http.ResponseWriter, r *http.Request) {
	if s.deps.ConversationDeliveries == nil {
		writeError(w, http.StatusServiceUnavailable, "conversation_delivery_storage_unavailable")
		return
	}
	id, err := idParam(r, "deliveryID")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_delivery_id")
		return
	}
	var input outboxFailureRequest
	if !decodeJSONRequest(w, r, &input, 4<<10) {
		return
	}
	attempt, ok := outboxAttempt(input.LeaseToken)
	code := strings.TrimSpace(input.ErrorCode)
	if !ok || code == "" || len(code) > 120 {
		writeError(w, http.StatusBadRequest, "invalid_failure")
		return
	}
	if input.Permanent {
		err = s.deps.ConversationDeliveries.MarkDeliveryFailed(r.Context(), id, code, attempt)
	} else {
		if input.RetryAfterSeconds < 1 {
			input.RetryAfterSeconds = 1
		}
		if input.RetryAfterSeconds > 86400 {
			input.RetryAfterSeconds = 86400
		}
		err = s.deps.ConversationDeliveries.ScheduleDeliveryRetry(
			r.Context(), id, code, time.Duration(input.RetryAfterSeconds)*time.Second, attempt,
		)
	}
	if err != nil {
		mapError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}



func (s *Server) internalNotifyLessonCompleted(w http.ResponseWriter, r *http.Request) {
	if s.deps.NotificationEvents == nil {
		writeError(w, http.StatusServiceUnavailable, "notification_event_storage_unavailable")
		return
	}
	var input struct {
		StudentID int64 \`json:"student_id"\`
		LessonEnrollmentID int64 \`json:"lesson_enrollment_id"\`
		IdempotencyKey string \`json:"idempotency_key"\`
	}
	if !decodeJSONRequest(w, r, &input, 4<<10) {
		return
	}
	expectedKey := "lesson-completed-" + strconv.FormatInt(input.LessonEnrollmentID, 10)
	if input.StudentID <= 0 || input.LessonEnrollmentID <= 0 || input.IdempotencyKey != expectedKey {
		writeError(w, http.StatusBadRequest, "invalid_lesson_completion_event")
		return
	}
	if err := s.deps.NotificationEvents.EnqueueStudentLessonCompleted(r.Context(), input.StudentID, input.LessonEnrollmentID); err != nil {
		mapError(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}
