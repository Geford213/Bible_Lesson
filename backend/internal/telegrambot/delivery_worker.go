package telegrambot

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

const (
	deliveryPollInterval = time.Second
	deliveryLease        = 2 * time.Minute
	maxDeliveryAttempts  = 12
)

type ConversationDeliveryQueue interface {
	ClaimDueDelivery(context.Context, time.Duration) (domain.ConversationDelivery, error)
	MarkDeliverySent(context.Context, int64) error
	ScheduleDeliveryRetry(context.Context, int64, string, time.Duration) error
	MarkDeliveryFailed(context.Context, int64, string) error
	CheckCuratorDelivery(context.Context, int64, int64, int64) (domain.DeliveryAuthorization, error)
	IsCurrentAdminEscalation(context.Context, int64, int64, int64) (bool, error)
	DeferDelivery(context.Context, int64, time.Time) error
	MarkDeliveryCancelled(context.Context, int64) error
}

// DeliveryWorker отправляет ответы куратора через уже используемый Telegram Bot API client.
type DeliveryWorker struct {
	queue           ConversationDeliveryQueue
	api             TelegramAPI
	notificationAPI TelegramAPI
	logger          *slog.Logger
	panelURL        string
	now             func() time.Time
}

func NewDeliveryWorker(queue ConversationDeliveryQueue, api TelegramAPI, logger *slog.Logger) *DeliveryWorker {
	if logger == nil {
		logger = slog.Default()
	}
	return &DeliveryWorker{queue: queue, api: api, notificationAPI: api, logger: logger, now: time.Now}
}

// SetNotificationAPI routes staff-facing messages through the dedicated notification bot.
// A nil API disables staff-message delivery instead of falling back to the learning bot.
func (w *DeliveryWorker) SetNotificationAPI(api TelegramAPI) {
	w.notificationAPI = api
}

func (w *DeliveryWorker) SetPanelURL(panelURL string) {
	parsed, err := url.Parse(strings.TrimSpace(panelURL))
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" || parsed.User != nil {
		w.panelURL = ""
		return
	}
	w.panelURL = parsed.String()
}

func (w *DeliveryWorker) Run(ctx context.Context) error {
	if w.queue == nil || (w.api == nil && w.notificationAPI == nil) {
		return errors.New("Telegram delivery worker is not configured")
	}
	for {
		if ctx.Err() != nil {
			return nil
		}
		delivery, err := w.queue.ClaimDueDelivery(ctx, deliveryLease)
		if errors.Is(err, domain.ErrNotFound) {
			if !wait(ctx, deliveryPollInterval) {
				return nil
			}
			continue
		}
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			w.logger.Error("не удалось получить задание Telegram outbox", "error", err)
			if !wait(ctx, 2*time.Second) {
				return nil
			}
			continue
		}
		w.deliver(ctx, delivery)
	}
}

func (w *DeliveryWorker) deliver(ctx context.Context, delivery domain.ConversationDelivery) {
	if delivery.AttemptCount > maxDeliveryAttempts {
		if err := w.queue.MarkDeliveryFailed(ctx, delivery.ID, "retry_limit_exceeded"); err != nil {
			w.logger.Error("не удалось завершить задание после исчерпания попыток", "delivery_id", delivery.ID, "error", err)
		}
		return
	}
	if delivery.PreparationErrorCode != "" {
		if err := w.queue.MarkDeliveryFailed(ctx, delivery.ID, delivery.PreparationErrorCode); err != nil {
			w.logger.Error("не удалось сохранить состояние Telegram-доставки", "delivery_id", delivery.ID, "staff_id", delivery.RecipientStaffID, "error", err)
		} else {
			w.logger.Warn("Telegram-доставка не отправлена", "delivery_id", delivery.ID, "staff_id", delivery.RecipientStaffID, "error_code", delivery.PreparationErrorCode)
		}
		return
	}

	now := time.Now
	if w.now != nil {
		now = w.now
	}
	if delivery.Channel == "telegram" && delivery.StudentInLessonMode {
		if err := w.queue.DeferDelivery(ctx, delivery.ID, now().Add(time.Minute)); err != nil {
			w.logger.Error("не удалось отложить ответ куратора до выхода ученика с экрана урока", "delivery_id", delivery.ID, "error", err)
		}
		return
	}

	var bodyText string
	var markup *InlineKeyboardMarkup
	switch delivery.Channel {
	case "curator_telegram", "curator_transfer", "curator_reminder_4h", "curator_reminder_24h", "curator_unread_reminder":
		authorization, err := w.queue.CheckCuratorDelivery(ctx, delivery.ID, delivery.RecipientStaffID, delivery.RecipientChatID)
		if err != nil {
			if ctx.Err() == nil {
				if retryErr := w.queue.ScheduleDeliveryRetry(ctx, delivery.ID, "curator_authorization_check_failed", deliveryBackoff(delivery.AttemptCount)); retryErr != nil {
					w.logger.Error("не удалось повторить проверку адресата Telegram-уведомления", "delivery_id", delivery.ID, "error", retryErr)
				}
			}
			return
		}
		if !authorization.Current {
			if err := w.queue.MarkDeliveryCancelled(ctx, delivery.ID); err != nil {
				w.logger.Error("не удалось отменить неактуальное уведомление куратора", "delivery_id", delivery.ID, "error", err)
			}
			return
		}
		// Settings are fetched again after the lease was claimed so preference changes
		// made while the task was waiting take effect before the Telegram API call.
		delivery.NotificationsEnabled = authorization.NotificationsEnabled
		delivery.ReminderEnabled = authorization.RemindersEnabled
		delivery.QuietHoursEnabled = authorization.QuietHoursEnabled
		delivery.Timezone = authorization.Timezone
		delivery.QuietStart = authorization.QuietStart
		delivery.QuietEnd = authorization.QuietEnd
		if delivery.Channel == "curator_unread_reminder" &&
			(!authorization.UnreadMessage || authorization.UnreadReminderIntervalMinutes <= 0) {
			if err := w.queue.MarkDeliveryCancelled(ctx, delivery.ID); err != nil {
				w.logger.Error("не удалось отменить повтор уже прочитанного сообщения", "delivery_id", delivery.ID, "error", err)
			}
			return
		}
		if (delivery.Channel == "curator_reminder_4h" || delivery.Channel == "curator_reminder_24h") &&
			(!authorization.RemindersEnabled || !delivery.ReminderEnabled) {
			if err := w.queue.MarkDeliveryCancelled(ctx, delivery.ID); err != nil {
				w.logger.Error("не удалось отменить отключённое напоминание", "delivery_id", delivery.ID, "error", err)
			}
			return
		}
		if !delivery.NotificationsEnabled {
			if err := w.queue.DeferDelivery(ctx, delivery.ID, now().Add(15*time.Minute)); err != nil {
				w.logger.Error("не удалось перенести уведомление на время после паузы", "delivery_id", delivery.ID, "error", err)
			}
			return
		}
		if delivery.QuietHoursEnabled {
			nextAllowed, err := nextAllowedNotificationTime(now(), delivery.Timezone, delivery.QuietStart, delivery.QuietEnd)
			if err != nil {
				if markErr := w.queue.MarkDeliveryFailed(ctx, delivery.ID, "invalid_notification_timezone"); markErr != nil {
					w.logger.Error("не удалось сохранить ошибку часового пояса куратора", "delivery_id", delivery.ID, "error", markErr)
				}
				return
			}
			if nextAllowed.After(now()) {
				if err := w.queue.DeferDelivery(ctx, delivery.ID, nextAllowed); err != nil {
					w.logger.Error("не удалось перенести уведомление до окончания тихих часов", "delivery_id", delivery.ID, "error", err)
				}
				return
			}
		}
		switch delivery.Channel {
		case "curator_telegram":
			bodyText = formatCuratorNotification(delivery, w.conversationURL(delivery.ConversationID) != "")
		case "curator_transfer":
			bodyText = formatCuratorTransfer(delivery)
		case "curator_unread_reminder":
			bodyText = formatCuratorUnreadReminder(delivery)
		default:
			bodyText = formatCuratorReminder(delivery)
		}
	case "admin_escalation":
		current, err := w.queue.IsCurrentAdminEscalation(ctx, delivery.ID, delivery.RecipientStaffID, delivery.RecipientChatID)
		if err != nil {
			if ctx.Err() == nil {
				if retryErr := w.queue.ScheduleDeliveryRetry(ctx, delivery.ID, "admin_authorization_check_failed", deliveryBackoff(delivery.AttemptCount)); retryErr != nil {
					w.logger.Error("не удалось повторить проверку администратора для эскалации", "delivery_id", delivery.ID, "error", retryErr)
				}
			}
			return
		}
		if !current {
			if err := w.queue.MarkDeliveryCancelled(ctx, delivery.ID); err != nil {
				w.logger.Error("не удалось отменить неактуальную эскалацию", "delivery_id", delivery.ID, "error", err)
			}
			return
		}
		bodyText = formatAdminEscalation(delivery)
	case "telegram":
		bodyText = formatCuratorReply(delivery)
		markup = keyboard(button("К курсам", "courses"), button("Написать куратору", "chat:start"))
	default:
		bodyText = delivery.BodyText
	}

	if conversationURL := w.conversationURL(delivery.ConversationID); conversationURL != "" &&
		(delivery.Channel == "curator_telegram" || delivery.Channel == "curator_transfer" ||
			delivery.Channel == "curator_reminder_4h" || delivery.Channel == "curator_reminder_24h" ||
			delivery.Channel == "curator_unread_reminder" || delivery.Channel == "admin_escalation") {
		markup = &InlineKeyboardMarkup{InlineKeyboard: [][]InlineKeyboardButton{{
			{Text: "Открыть диалог", URL: conversationURL},
		}}}
	}

	api := w.api
	switch delivery.Channel {
	case "curator_telegram", "curator_transfer", "curator_reminder_4h", "curator_reminder_24h", "curator_unread_reminder", "admin_escalation":
		api = w.notificationAPI
	}
	if api == nil {
		if err := w.queue.DeferDelivery(ctx, delivery.ID, now().Add(15*time.Minute)); err != nil {
			w.logger.Error("не удалось отложить уведомление до настройки Telegram-бота", "delivery_id", delivery.ID, "error", err)
		}
		return
	}
	var err error
	if markup != nil {
		_, err = api.SendMessageWithKeyboard(ctx, delivery.RecipientChatID, bodyText, markup)
	} else {
		err = api.SendMessage(ctx, delivery.RecipientChatID, bodyText)
	}
	if err == nil {
		if err := w.queue.MarkDeliverySent(ctx, delivery.ID); err != nil {
			// Telegram мог принять сообщение до ошибки PostgreSQL. После lease возможен повтор и дубль.
			w.logger.Error("Telegram принял сообщение, но статус доставки не сохранён", "delivery_id", delivery.ID, "error", err)
		}
		return
	}
	if ctx.Err() != nil {
		return
	}
	errorCode, permanent, retryAfter := classifyDeliveryError(err)
	if permanent {
		if markErr := w.queue.MarkDeliveryFailed(ctx, delivery.ID, errorCode); markErr != nil {
			w.logger.Error("не удалось сохранить окончательную ошибку Telegram", "delivery_id", delivery.ID, "error", markErr)
		}
		w.logger.Warn("Telegram не принял сообщение; повторная доставка не планируется",
			"delivery_id", delivery.ID, "error_code", errorCode,
			"error_kind", classifyTelegramAPIError(err), "error", err)
		return
	}
	if delivery.AttemptCount >= maxDeliveryAttempts {
		if markErr := w.queue.MarkDeliveryFailed(ctx, delivery.ID, "retry_limit_exceeded"); markErr != nil {
			w.logger.Error("не удалось сохранить исчерпание попыток Telegram", "delivery_id", delivery.ID, "error", markErr)
		}
		return
	}
	if retryAfter <= 0 {
		retryAfter = deliveryBackoff(delivery.AttemptCount)
	}
	if markErr := w.queue.ScheduleDeliveryRetry(ctx, delivery.ID, errorCode, retryAfter); markErr != nil {
		w.logger.Error("не удалось запланировать повтор Telegram-доставки",
			"delivery_id", delivery.ID, "error_code", errorCode,
			"error_kind", classifyTelegramAPIError(err), "error", markErr)
		return
	}
	w.logger.Warn("повтор Telegram-доставки запланирован",
		"delivery_id", delivery.ID, "error_code", errorCode,
		"error_kind", classifyTelegramAPIError(err), "retry_after", retryAfter)
}
