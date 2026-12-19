package httpserver

import (
	"errors"
	"net/http"
	"strings"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

func (h *miniAppHandler) studentConversationUnread(w http.ResponseWriter, r *http.Request) {
	student, ok := h.getStudent(w, r)
	if !ok {
		return
	}
	if h.deps.Conversations == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "mini_app_unavailable"})
		return
	}
	unread, err := h.deps.Conversations.UnreadCountForStudent(r.Context(), student.ID)
	if err != nil {
		writeMiniAppDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, miniAppConversationUnreadResponse{UnreadCount: unread})
}

func (h *miniAppHandler) studentConversation(w http.ResponseWriter, r *http.Request) {
	student, ok := h.getStudent(w, r)
	if !ok {
		return
	}
	if h.deps.Conversations == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "mini_app_unavailable"})
		return
	}
	conversation, err := h.deps.Conversations.GetForStudent(r.Context(), student.ID)
	if errors.Is(err, domain.ErrNotFound) {
		conversation = domain.Conversation{StudentID: student.ID, Status: "not_created"}
	} else if err != nil {
		writeMiniAppDomainError(w, err)
		return
	}
	messages := make([]domain.ConversationMessage, 0)
	if conversation.ID > 0 {
		messages, err = h.deps.Conversations.ListMessagesForStudent(r.Context(), student.ID, conversation.ID, 0, 51)
		if err != nil {
			writeMiniAppDomainError(w, err)
			return
		}
	}
	hasMore := len(messages) > 50
	if hasMore {
		messages = messages[:50]
	}
	unread, err := h.deps.Conversations.UnreadCountForStudent(r.Context(), student.ID)
	if err != nil {
		writeMiniAppDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, miniAppConversationResponse{
		Conversation: miniAppConversationInfo{ID: conversation.ID, Status: conversation.Status},
		Messages:     miniAppConversationMessagesFromDomain(messages),
		HasMore:      hasMore,
		UnreadCount:  unread,
	})
}
func (h *miniAppHandler) studentConversationMessages(w http.ResponseWriter, r *http.Request) {
	student, ok := h.getStudent(w, r)
	if !ok {
		return
	}
	if h.deps.Conversations == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "mini_app_unavailable"})
		return
	}
	beforeID, err := parseNonNegativeQueryID(r.URL.Query().Get("before_message_id"))
	if err != nil || beforeID == 0 {
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_before_message_id"})
		return
	}
	conversation, err := h.deps.Conversations.GetForStudent(r.Context(), student.ID)
	if errors.Is(err, domain.ErrNotFound) {
		writeJSON(w, http.StatusOK, miniAppConversationMessagesResponse{
			Messages: []miniAppConversationMessage{}, HasMore: false,
		})
		return
	}
	if err != nil {
		writeMiniAppDomainError(w, err)
		return
	}
	messages, err := h.deps.Conversations.ListMessagesForStudent(r.Context(), student.ID, conversation.ID, beforeID, 51)
	if err != nil {
		writeMiniAppDomainError(w, err)
		return
	}
	hasMore := len(messages) > 50
	if hasMore {
		messages = messages[:50]
	}
	if messages == nil {
		messages = []domain.ConversationMessage{}
	}
	writeJSON(w, http.StatusOK, miniAppConversationMessagesResponse{
		Messages: miniAppConversationMessagesFromDomain(messages),
		HasMore:  hasMore,
	})
}
func (h *miniAppHandler) studentConversationRead(w http.ResponseWriter, r *http.Request) {
	student, ok := h.getStudent(w, r)
	if !ok {
		return
	}
	if h.deps.Conversations == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "mini_app_unavailable"})
		return
	}
	conversation, err := h.deps.Conversations.GetOrCreateForStudent(r.Context(), student.ID)
	if err != nil {
		writeMiniAppDomainError(w, err)
		return
	}
	if _, err := h.deps.Conversations.MarkReadForStudent(r.Context(), student.ID, conversation.ID); err != nil {
		writeMiniAppDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *miniAppHandler) studentSendConversationMessage(w http.ResponseWriter, r *http.Request) {
	student, ok := h.getStudent(w, r)
	if !ok {
		return
	}
	if h.deps.Conversations == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "mini_app_unavailable"})
		return
	}
	var input miniAppConversationMessageRequest
	if !decodeMiniAppJSON(w, r, &input) {
		return
	}
	if strings.TrimSpace(input.IdempotencyKey) == "" || len(input.IdempotencyKey) > 128 {
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_message"})
		return
	}
	conversation, err := h.deps.Conversations.GetOrCreateForStudent(r.Context(), student.ID)
	if err != nil {
		writeMiniAppDomainError(w, err)
		return
	}
	message, err := h.deps.Conversations.CreateStudentMiniAppMessage(r.Context(), domain.CreateStudentMiniAppConversationMessageParams{
		StudentID:       student.ID,
		ConversationID:  conversation.ID,
		ClientMessageID: input.IdempotencyKey,
		BodyText:        input.BodyText,
	})
	if err != nil {
		writeMiniAppDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, miniAppConversationMessageFromDomain(message))
}

func miniAppConversationMessagesFromDomain(messages []domain.ConversationMessage) []miniAppConversationMessage {
	result := make([]miniAppConversationMessage, 0, len(messages))
	for _, message := range messages {
		result = append(result, miniAppConversationMessageFromDomain(message))
	}
	return result
}

func miniAppConversationMessageFromDomain(message domain.ConversationMessage) miniAppConversationMessage {
	return miniAppConversationMessage{
		ID:          message.ID,
		SenderType:  message.SenderType,
		MessageType: message.MessageType,
		BodyText:    message.BodyText,
		CreatedAt:   message.CreatedAt,
	}
}

