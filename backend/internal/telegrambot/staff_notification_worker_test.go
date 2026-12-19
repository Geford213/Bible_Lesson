package telegrambot

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

type staffNotificationQueueStub struct {
	sent      bool
	failed    bool
	cancelled bool
	deferred  time.Time
	retried   bool
	errorCode string
}

func (s *staffNotificationQueueStub) ClaimDueStaffEventNotification(context.Context, time.Duration) (domain.StaffEventNotification, error) {
	return domain.StaffEventNotification{}, domain.ErrNotFound
}
func (s *staffNotificationQueueStub) MarkStaffEventNotificationSent(context.Context, int64) error {
	s.sent = true
	return nil
}
func (s *staffNotificationQueueStub) DeferStaffEventNotification(_ context.Context, _ int64, until time.Time) error {
	s.deferred = until
	return nil
}
func (s *staffNotificationQueueStub) ScheduleStaffEventNotificationRetry(_ context.Context, _ int64, code string, _ time.Duration) error {
	s.retried, s.errorCode = true, code
	return nil
}
func (s *staffNotificationQueueStub) MarkStaffEventNotificationFailed(_ context.Context, _ int64, code string) error {
	s.failed, s.errorCode = true, code
	return nil
}
func (s *staffNotificationQueueStub) MarkStaffEventNotificationCancelled(context.Context, int64) error {
	s.cancelled = true
	return nil
}

func TestStaffNotificationWorkerSendsStudentEventsThroughNotificationBot(t *testing.T) {
	cases := []domain.StaffEventNotification{
		{
			ID: 1, EventType: "student_lesson_completed", RecipientChatID: 123,
			StudentDisplayName: "Мария", LessonTitle: "Вера и надежда", CourseTitle: "Основы веры",
			Current: true, NotificationsEnabled: true,
		},
		{
			ID: 2, EventType: "student_message_received", RecipientChatID: 123,
			StudentDisplayName: "Мария", ConversationID: 77, MessageType: "text", MessageText: "Помогите с заданием",
			Current: true, NotificationsEnabled: true, UnreadMessage: true, UnreadReminderIntervalMinutes: 60,
		},
	}
	for _, delivery := range cases {
		t.Run(delivery.EventType, func(t *testing.T) {
			api := &fakeAPI{}
			queue := &staffNotificationQueueStub{}
			worker := NewStaffNotificationWorker(queue, api, slog.New(slog.NewTextHandler(io.Discard, nil)))
			worker.deliver(context.Background(), delivery)
			if !queue.sent || queue.failed || queue.retried || len(api.messages) != 1 {
				t.Fatalf("notification was not delivered: queue=%+v messages=%+v", queue, api.messages)
			}
		})
	}
}

func TestStaffNotificationWorkerHonorsCurrentRecipientAndQuietHours(t *testing.T) {
	t.Run("revoked role", func(t *testing.T) {
		api := &fakeAPI{}
		queue := &staffNotificationQueueStub{}
		worker := NewStaffNotificationWorker(queue, api, nil)
		worker.deliver(context.Background(), domain.StaffEventNotification{ID: 3, Current: false})
		if !queue.cancelled || len(api.messages) != 0 {
			t.Fatalf("stale notification was not cancelled: %+v", queue)
		}
	})
	t.Run("unlinked account", func(t *testing.T) {
		api := &fakeAPI{}
		queue := &staffNotificationQueueStub{}
		worker := NewStaffNotificationWorker(queue, api, nil)
		worker.deliver(context.Background(), domain.StaffEventNotification{ID: 4, Current: true})
		if !queue.failed || queue.errorCode != "staff_telegram_not_linked" {
			t.Fatalf("missing Telegram link was not recorded: %+v", queue)
		}
	})
	t.Run("quiet hours", func(t *testing.T) {
		api := &fakeAPI{}
		queue := &staffNotificationQueueStub{}
		worker := NewStaffNotificationWorker(queue, api, nil)
		worker.now = func() time.Time { return time.Date(2026, 12, 19, 23, 0, 0, 0, time.UTC) }
		worker.deliver(context.Background(), domain.StaffEventNotification{
			ID: 5, EventType: "student_lesson_completed", RecipientChatID: 123,
			StudentDisplayName: "Мария", Current: true, NotificationsEnabled: true,
			QuietHoursEnabled: true, Timezone: "UTC", QuietStart: "22:00", QuietEnd: "08:00",
		})
		if !queue.deferred.Equal(time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)) || len(api.messages) != 0 {
			t.Fatalf("quiet-hours delivery was not deferred: %+v", queue)
		}
	})
}

func TestStaffNotificationWorkerRetriesTemporaryTelegramFailure(t *testing.T) {
	api := &fakeAPI{sendErr: errors.New("temporary network failure")}
	queue := &staffNotificationQueueStub{}
	worker := NewStaffNotificationWorker(queue, api, nil)
	worker.deliver(context.Background(), domain.StaffEventNotification{
		ID: 6, EventType: "student_lesson_completed", RecipientChatID: 123,
		StudentDisplayName: "Мария", LessonTitle: "Урок", Current: true, NotificationsEnabled: true,
	})
	if !queue.retried || queue.failed {
		t.Fatalf("temporary Telegram failure should be retried: %+v", queue)
	}
}
func TestStaffNotificationWorkerStopsRepeatingAdminAlertAfterCuratorReadsMessage(t *testing.T) {
	api := &fakeAPI{}
	queue := &staffNotificationQueueStub{}
	worker := NewStaffNotificationWorker(queue, api, nil)
	worker.deliver(context.Background(), domain.StaffEventNotification{
		ID: 7, EventType: "student_message_received", RecipientChatID: 123,
		StudentDisplayName: "Мария", ConversationID: 77, MessageType: "text",
		MessageText: "Помогите с заданием", Current: true, NotificationsEnabled: true,
		UnreadMessage: false, UnreadReminderIntervalMinutes: 60, IsUnreadReminder: true,
	})
	if !queue.cancelled || queue.sent || len(api.messages) != 0 {
		t.Fatalf("admin repeat should stop after the conversation message is read: queue=%+v messages=%+v", queue, api.messages)
	}
}

func TestStaffNotificationWorkerLabelsRepeatedAdminAlert(t *testing.T) {
	api := &fakeAPI{}
	queue := &staffNotificationQueueStub{}
	worker := NewStaffNotificationWorker(queue, api, nil)
	worker.deliver(context.Background(), domain.StaffEventNotification{
		ID: 8, EventType: "student_message_received", RecipientChatID: 123,
		StudentDisplayName: "Мария", ConversationID: 77, MessageType: "text",
		MessageText: "Помогите с заданием", Current: true, NotificationsEnabled: true,
		UnreadMessage: true, UnreadReminderIntervalMinutes: 360, IsUnreadReminder: true,
	})
	if !queue.sent || len(api.messages) != 1 || !strings.Contains(api.messages[0].text, "всё ещё не прочитано") {
		t.Fatalf("repeated admin alert was not delivered with a reminder label: queue=%+v messages=%+v", queue, api.messages)
	}
}
func TestStaffNotificationWorkerSendsFirstAdminAlertWhenRepeatsAreDisabled(t *testing.T) {
	api := &fakeAPI{}
	queue := &staffNotificationQueueStub{}
	worker := NewStaffNotificationWorker(queue, api, nil)
	worker.deliver(context.Background(), domain.StaffEventNotification{
		ID: 9, EventType: "student_message_received", RecipientChatID: 123,
		StudentDisplayName: "Мария", ConversationID: 77, MessageType: "text",
		MessageText: "Помогите с заданием", Current: true, NotificationsEnabled: true,
		UnreadMessage: true, UnreadReminderIntervalMinutes: 0, IsUnreadReminder: false,
	})
	if !queue.sent || queue.cancelled || len(api.messages) != 1 {
		t.Fatalf("disabling repeats must not suppress the first notification: queue=%+v messages=%+v", queue, api.messages)
	}
}
