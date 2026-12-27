package httpapi

import (
	"net/http"
	"strconv"
	"strings"
	"time"
)

type studentDeliveryClaimRequest struct {
	Channel string `json:"channel"`
	LeaseSeconds int64 `json:"lease_seconds"`
}

func (s *Server) internalStudentDeliveryClaim(w http.ResponseWriter, r *http.Request) {
	if s.deps.ConversationDeliveries == nil {
		writeError(w, http.StatusServiceUnavailable, "conversation_delivery_storage_unavailable")
		return
	}
	var input studentDeliveryClaimRequest
	if !decodeJSONRequest(w, r, &input, 2<<10) {
		return
	}
	if input.Channel != "telegram" {
		writeError(w, http.StatusBadRequest, "invalid_delivery_channel")
		return
	}
	if input.LeaseSeconds < 1 || input.LeaseSeconds > 900 {
		input.LeaseSeconds = 120
	}
	delivery, err := s.deps.ConversationDeliveries.ClaimDueDelivery(r.Context(), time.Duration(input.LeaseSeconds)*time.Second, "telegram")
	if err != nil {
		mapError(w, err)
		return
	}
	if delivery.ID <= 0 || delivery.AttemptCount <= 0 {
		writeError(w, http.StatusInternalServerError, "invalid_outbox_claim")
		return
	}
	studentDelivery := map[string]any{
		"id": delivery.ID,
		"conversation_id": delivery.ConversationID,
		"recipient_chat_id": delivery.RecipientChatID,
		"body_text": delivery.BodyText,
		"message_sender_display_name": delivery.MessageSenderDisplayName,
		"student_in_lesson_mode": delivery.StudentInLessonMode,
		"preparation_error_code": delivery.PreparationErrorCode,
		"attempt_count": delivery.AttemptCount,
		"created_at": delivery.CreatedAt,
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"delivery": studentDelivery,
		"lease_token": strconv.Itoa(delivery.AttemptCount),
	})
}

func (s *Server) internalStudentDeliveryAuthorize(w http.ResponseWriter, r *http.Request) {
	id, ok := parsePositiveID(w, r.PathValue("deliveryID"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_delivery_id")
		return
	}
	var input outboxLeaseRequest
	if !decodeJSONRequest(w, r, &input, 2<<10) {
		return
	}
	attempt, valid := outboxAttempt(input.LeaseToken)
	if !valid {
		writeError(w, http.StatusBadRequest, "invalid_lease_token")
		return
	}
	authorization, err := s.deps.ConversationDeliveries.AuthorizeStudentDelivery(r.Context(), id, attempt)
	if err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, authorization)
}

func (s *Server) internalStudentDeliverySent(w http.ResponseWriter, r *http.Request) {
	id, ok := parsePositiveID(w, r.PathValue("deliveryID"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_delivery_id")
		return
	}
	var input outboxLeaseRequest
	if !decodeJSONRequest(w, r, &input, 2<<10) {
		return
	}
	attempt, valid := outboxAttempt(input.LeaseToken)
	if !valid {
		writeError(w, http.StatusBadRequest, "invalid_lease_token")
		return
	}
	if err := s.deps.ConversationDeliveries.MarkDeliverySent(r.Context(), id, attempt); err != nil {
		mapError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) internalStudentDeliveryRetry(w http.ResponseWriter, r *http.Request) {
	id, ok := parsePositiveID(w, r.PathValue("deliveryID"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_delivery_id")
		return
	}
	var input outboxFailureRequest
	if !decodeJSONRequest(w, r, &input, 4<<10) {
		return
	}
	attempt, valid := outboxAttempt(input.LeaseToken)
	code := strings.TrimSpace(input.ErrorCode)
	if !valid || code == "" || len(code) > 120 {
		writeError(w, http.StatusBadRequest, "invalid_failure")
		return
	}
	if input.RetryAfterSeconds < 1 {
		input.RetryAfterSeconds = 1
	}
	if input.RetryAfterSeconds > 86400 {
		input.RetryAfterSeconds = 86400
	}
	if err := s.deps.ConversationDeliveries.ScheduleDeliveryRetry(r.Context(), id, code, time.Duration(input.RetryAfterSeconds)*time.Second, attempt); err != nil {
		mapError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) internalStudentDeliveryFailed(w http.ResponseWriter, r *http.Request) {
	id, ok := parsePositiveID(w, r.PathValue("deliveryID"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_delivery_id")
		return
	}
	var input outboxFailureRequest
	if !decodeJSONRequest(w, r, &input, 4<<10) {
		return
	}
	attempt, valid := outboxAttempt(input.LeaseToken)
	code := strings.TrimSpace(input.ErrorCode)
	if !valid || code == "" || len(code) > 120 {
		writeError(w, http.StatusBadRequest, "invalid_failure")
		return
	}
	if err := s.deps.ConversationDeliveries.MarkDeliveryFailed(r.Context(), id, code, attempt); err != nil {
		mapError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) internalStudentDeliveryDefer(w http.ResponseWriter, r *http.Request) {
	id, ok := parsePositiveID(w, r.PathValue("deliveryID"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_delivery_id")
		return
	}
	var input struct {
		LeaseToken string `json:"lease_token"`
		DeferUntil time.Time `json:"defer_until"`
	}
	if !decodeJSONRequest(w, r, &input, 2<<10) {
		return
	}
	attempt, valid := outboxAttempt(input.LeaseToken)
	if !valid || input.DeferUntil.IsZero() {
		writeError(w, http.StatusBadRequest, "invalid_defer_request")
		return
	}
	if err := s.deps.ConversationDeliveries.DeferDelivery(r.Context(), id, input.DeferUntil.UTC(), attempt); err != nil {
		mapError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}


func (s *Server) internalStudentDeliveryCancelled(w http.ResponseWriter, r *http.Request) {
	id, ok := parsePositiveID(w, r.PathValue("deliveryID"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_delivery_id")
		return
	}
	var input outboxLeaseRequest
	if !decodeJSONRequest(w, r, &input, 2<<10) {
		return
	}
	attempt, valid := outboxAttempt(input.LeaseToken)
	if !valid {
		writeError(w, http.StatusBadRequest, "invalid_lease_token")
		return
	}
	if err := s.deps.ConversationDeliveries.MarkDeliveryCancelled(r.Context(), id, attempt); err != nil {
		mapError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
