package service

import (
	"context"
	"testing"
	"time"

	"github.com/Quantum103/Tele_arch/notifications_bot/internal/models"
	"github.com/Quantum103/Tele_arch/notifications_bot/internal/telegram"
)

type cancelAfterSendAPI struct {
	cancel context.CancelFunc
}

func (a *cancelAfterSendAPI) GetMe(context.Context) (telegram.User, error) { return telegram.User{}, nil }
func (a *cancelAfterSendAPI) DeleteWebhook(context.Context) error { return nil }
func (a *cancelAfterSendAPI) GetUpdates(context.Context, int64, int) ([]telegram.Update, error) {
	return nil, nil
}
func (a *cancelAfterSendAPI) SendMessage(context.Context, int64, string) error {
	a.cancel()
	return nil
}
func (a *cancelAfterSendAPI) SendMessageWithKeyboard(context.Context, int64, string, *telegram.InlineKeyboardMarkup) (int64, error) {
	a.cancel()
	return 1, nil
}
func (a *cancelAfterSendAPI) EditMessageText(context.Context, int64, int64, string, *telegram.InlineKeyboardMarkup) error {
	return nil
}
func (a *cancelAfterSendAPI) AnswerCallbackQuery(context.Context, string, string) error { return nil }

type finalizationQueue struct {
	completed              bool
	completionContextError error
	completionOutcome      string
}

func (*finalizationQueue) ClaimDueStaffEventNotification(context.Context, time.Duration) (models.StaffEventNotification, error) {
	return models.StaffEventNotification{}, models.ErrNotFound
}
func (*finalizationQueue) AuthorizeStaffEventNotification(context.Context, int64, string) (models.StaffNotificationAuthorization, error) {
	return models.StaffNotificationAuthorization{Current: true, RecipientChatID: 456, NotificationsEnabled: true}, nil
}
func (q *finalizationQueue) CompleteStaffEventNotification(ctx context.Context, _ int64, _ string, outcome string, _ time.Time) error {
	q.completed = true
	q.completionContextError = ctx.Err()
	q.completionOutcome = outcome
	return nil
}
func (*finalizationQueue) FailStaffEventNotification(context.Context, int64, string, string, time.Duration, bool) error {
	return nil
}

func TestStaffNotificationPersistsSuccessfulSendAfterShutdownCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	queue := &finalizationQueue{}
	api := &cancelAfterSendAPI{cancel: cancel}
	worker := NewStaffNotificationWorker(queue, api, nil, nil)

	worker.deliver(ctx, models.StaffEventNotification{
		ID: 19, LeaseToken: "lease-19", AttemptCount: 1,
		EventType: "student_lesson_completed", StudentDisplayName: "Student",
		LessonTitle: "Lesson", NotificationsEnabled: true,
	})

	if ctx.Err() == nil {
		t.Fatal("test did not cancel the worker context during Telegram send")
	}
	if !queue.completed || queue.completionOutcome != "sent" {
		t.Fatalf("delivery completion = (%v, %q), want (true, sent)", queue.completed, queue.completionOutcome)
	}
	if queue.completionContextError != nil {
		t.Fatalf("completion used cancelled context: %v", queue.completionContextError)
	}
}
