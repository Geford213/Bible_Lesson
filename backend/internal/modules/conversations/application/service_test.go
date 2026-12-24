package application

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/conversations/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/conversations/ports"
)

type conversationStoreFake struct {
	ports.Store
	created domain.CreateStudentMessageParams
	message domain.Message
	err     error
}

func (f *conversationStoreFake) CreateStudentMessage(_ context.Context, p domain.CreateStudentMessageParams) (domain.Message, error) {
	f.created = p
	return f.message, f.err
}

func TestCreateStudentMessageValidatesAndAppliesResponsePolicy(t *testing.T) {
	store := &conversationStoreFake{message: domain.Message{ID: 10}}
	policy := ResponseWaitPolicy{
		FirstReminderAfter:  time.Hour,
		SecondReminderAfter: 2 * time.Hour,
		EscalationAfter:     3 * time.Hour,
	}
	service := NewService(store, nil, policy)
	if got, err := service.CreateStudentMessage(context.Background(), domain.CreateStudentMessageParams{
		StudentID: 1, TelegramChatID: 2, TelegramMessageID: 3, BodyText: "  hello  ",
	}); err != nil || got.ID != 10 {
		t.Fatalf("CreateStudentMessage = %+v, %v", got, err)
	}
	if store.created.BodyText != "hello" ||
		store.created.FirstReminderAfter != time.Hour ||
		store.created.SecondReminderAfter != 2*time.Hour ||
		store.created.EscalationAfter != 3*time.Hour {
		t.Fatalf("message was not normalized/policy-bound: %+v", store.created)
	}
}

func TestCreateStudentMessageRejectsInvalidAndOversizedPayloads(t *testing.T) {
	store := &conversationStoreFake{}
	service := NewService(store, nil, DefaultResponseWaitPolicy())
	_, err := service.CreateStudentMessage(context.Background(), domain.CreateStudentMessageParams{
		StudentID: 1, TelegramChatID: 2, TelegramMessageID: 3, BodyText: "  ",
	})
	if !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("empty body error = %v", err)
	}
	_, err = service.CreateStudentMessage(context.Background(), domain.CreateStudentMessageParams{
		StudentID: 1, TelegramChatID: 2, TelegramMessageID: 3, BodyText: strings.Repeat("я", maxMessageRunes+1),
	})
	if !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("oversized body error = %v", err)
	}
}
