package telegrambot

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

const staffNotificationPollInterval = time.Second

type StaffEventNotificationQueue interface {
	ClaimDueStaffEventNotification(context.Context, time.Duration) (domain.StaffEventNotification, error)
	MarkStaffEventNotificationSent(context.Context, int64) error
	DeferStaffEventNotification(context.Context, int64, time.Time) error
	ScheduleStaffEventNotificationRetry(context.Context, int64, string, time.Duration) error
	MarkStaffEventNotificationFailed(context.Context, int64, string) error
	MarkStaffEventNotificationCancelled(context.Context, int64) error
}

// StaffNotificationWorker delivers student activity events only through the dedicated bot.
type StaffNotificationWorker struct {
	queue StaffEventNotificationQueue
	api   TelegramAPI
	log   *slog.Logger
	now   func() time.Time
}

func NewStaffNotificationWorker(queue StaffEventNotificationQueue, api TelegramAPI, logger *slog.Logger) *StaffNotificationWorker {
	if logger == nil {
		logger = slog.Default()
	}
	return &StaffNotificationWorker{queue: queue, api: api, log: logger, now: time.Now}
}

func (w *StaffNotificationWorker) Run(ctx context.Context) error {
	if w == nil || w.queue == nil || w.api == nil {
		return errors.New("staff notification worker is not configured")
	}
	for {
		if ctx.Err() != nil {
			return nil
		}
		delivery, err := w.queue.ClaimDueStaffEventNotification(ctx, deliveryLease)
		if errors.Is(err, domain.ErrNotFound) {
			if !wait(ctx, staffNotificationPollInterval) {
				return nil
			}
			continue
		}
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			w.log.Error("не удалось получить событие для Telegram-уведомления сотрудника", "error", err)
			if !wait(ctx, 2*time.Second) {
				return nil
			}
			continue
		}
		w.deliver(ctx, delivery)
	}
}

func (w *StaffNotificationWorker) deliver(ctx context.Context, delivery domain.StaffEventNotification) {
	if delivery.ID <= 0 {
		return
	}
	if delivery.AttemptCount > maxDeliveryAttempts {
		if err := w.queue.MarkStaffEventNotificationFailed(ctx, delivery.ID, "retry_limit_exceeded"); err != nil {
			w.log.Error("не удалось завершить уведомление после исчерпания попыток", "delivery_id", delivery.ID, "error", err)
		}
		return
	}
	if delivery.Current == false {
		if err := w.queue.MarkStaffEventNotificationCancelled(ctx, delivery.ID); err != nil {
			w.log.Error("не удалось отменить уведомление неактуальному сотруднику", "delivery_id", delivery.ID, "error", err)
		}
		return
	}
	if delivery.EventType == "student_message_received" && delivery.IsUnreadReminder &&
		(!delivery.UnreadMessage || delivery.UnreadReminderIntervalMinutes <= 0) {
		if err := w.queue.MarkStaffEventNotificationCancelled(ctx, delivery.ID); err != nil {
			w.log.Error("не удалось отменить повтор прочитанного сообщения ученика", "delivery_id", delivery.ID, "error", err)
		}
		return
	}
	if delivery.RecipientChatID <= 0 {
		if err := w.queue.MarkStaffEventNotificationFailed(ctx, delivery.ID, "staff_telegram_not_linked"); err != nil {
			w.log.Error("не удалось сохранить отсутствие Telegram-привязки сотрудника", "delivery_id", delivery.ID, "error", err)
		}
		return
	}
	now := time.Now
	if w.now != nil {
		now = w.now
	}
	if !delivery.NotificationsEnabled {
		if err := w.queue.DeferStaffEventNotification(ctx, delivery.ID, now().Add(15*time.Minute)); err != nil {
			w.log.Error("не удалось отложить отключённое уведомление сотрудника", "delivery_id", delivery.ID, "error", err)
		}
		return
	}
	if delivery.QuietHoursEnabled {
		nextAllowed, err := nextAllowedNotificationTime(now(), delivery.Timezone, delivery.QuietStart, delivery.QuietEnd)
		if err != nil {
			if markErr := w.queue.MarkStaffEventNotificationFailed(ctx, delivery.ID, "invalid_notification_timezone"); markErr != nil {
				w.log.Error("не удалось сохранить ошибку часового пояса сотрудника", "delivery_id", delivery.ID, "error", markErr)
			}
			return
		}
		if nextAllowed.After(now()) {
			if err := w.queue.DeferStaffEventNotification(ctx, delivery.ID, nextAllowed); err != nil {
				w.log.Error("не удалось перенести уведомление на время после тихих часов", "delivery_id", delivery.ID, "error", err)
			}
			return
		}
	}
	text := formatStaffEventNotification(delivery)
	if text == "" {
		if err := w.queue.MarkStaffEventNotificationFailed(ctx, delivery.ID, "unsupported_student_event"); err != nil {
			w.log.Error("не удалось завершить неподдерживаемое событие ученика", "delivery_id", delivery.ID, "error", err)
		}
		return
	}
	if err := w.api.SendMessage(ctx, delivery.RecipientChatID, text); err == nil {
		if err := w.queue.MarkStaffEventNotificationSent(ctx, delivery.ID); err != nil {
			w.log.Error("Telegram принял уведомление, но состояние доставки не сохранилось", "delivery_id", delivery.ID, "error", err)
		}
		return
	} else if ctx.Err() == nil {
		code, permanent, retryAfter := classifyDeliveryError(err)
		if permanent {
			if markErr := w.queue.MarkStaffEventNotificationFailed(ctx, delivery.ID, code); markErr != nil {
				w.log.Error("не удалось завершить недоставляемое уведомление сотрудника", "delivery_id", delivery.ID, "error", markErr)
			}
			return
		}
		delay := deliveryBackoff(delivery.AttemptCount)
		if retryAfter > 0 {
			delay = retryAfter
		}
		if retryErr := w.queue.ScheduleStaffEventNotificationRetry(ctx, delivery.ID, code, delay); retryErr != nil {
			w.log.Error("не удалось запланировать повтор уведомления сотрудника", "delivery_id", delivery.ID, "error", retryErr)
		}
		w.log.Warn("уведомление сотрудника не доставлено, будет повтор", "delivery_id", delivery.ID, "error_code", code)
	}
}

func formatStaffEventNotification(delivery domain.StaffEventNotification) string {
	name := strings.TrimSpace(delivery.StudentDisplayName)
	if name == "" {
		name = "Ученик"
	}
	switch delivery.EventType {
	case "student_lesson_completed":
		lesson := strings.TrimSpace(delivery.LessonTitle)
		if lesson == "" {
			lesson = "урок"
		}
		course := strings.TrimSpace(delivery.CourseTitle)
		if course != "" {
			return "✅ Ученик завершил урок\n\nУченик: " + name + "\nУрок: " + lesson + "\nКурс: " + course
		}
		return "✅ Ученик завершил урок\n\nУченик: " + name + "\nУрок: " + lesson
	case "student_message_received":
		body := strings.TrimSpace(delivery.MessageText)
		if body == "" {
			switch delivery.MessageType {
			case "voice":
				body = "Голосовое сообщение"
			case "photo":
				body = "Фотография"
			case "document":
				body = "Документ"
			default:
				body = "Новое сообщение"
			}
		}
		body = truncateStaffNotificationText(body, 1800)
		if delivery.IsUnreadReminder {
			return "⏰ Напоминание: сообщение ученика " + name + " всё ещё не прочитано.\n\nДиалог: №" +
				intString(delivery.ConversationID) + "\n\n" + body
		}
		return "✉️ Ученик написал сообщение\n\nУченик: " + name +
			"\nДиалог: №" + intString(delivery.ConversationID) + "\n\n" + body
	default:
		return ""
	}
}

func truncateStaffNotificationText(value string, maxRunes int) string {
	if maxRunes <= 0 || !utf8.ValidString(value) {
		return ""
	}
	runes := []rune(value)
	if len(runes) <= maxRunes {
		return value
	}
	return string(runes[:maxRunes]) + "…"
}

func intString(value int64) string {
	if value <= 0 {
		return "—"
	}
	return strconv.FormatInt(value, 10)
}
