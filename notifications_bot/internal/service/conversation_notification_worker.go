package service

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/Quantum103/Tele_arch/notifications_bot/internal/models"
	"github.com/Quantum103/Tele_arch/notifications_bot/internal/telegram"
)

const conversationNotificationPollInterval = time.Second

type ConversationNotificationQueue interface {
	ClaimDueConversationDelivery(context.Context, time.Duration) (models.ConversationDelivery, error)
	AuthorizeConversationDelivery(context.Context, int64, string) (models.DeliveryAuthorization, error)
	CompleteConversationDelivery(context.Context, int64, string, string, time.Time) error
	FailConversationDelivery(context.Context, int64, string, string, time.Duration, bool) error
}

type ConversationNotificationWorker struct {
	queue    ConversationNotificationQueue
	api      telegram.API
	gate     *SendGate
	logger   *slog.Logger
	panelURL string
	now      func() time.Time
}

func NewConversationNotificationWorker(queue ConversationNotificationQueue, api telegram.API, gate *SendGate, panelURL string, logger *slog.Logger) *ConversationNotificationWorker {
	if logger == nil {
		logger = slog.Default()
	}
	panelURL = strings.TrimSpace(panelURL)
	if panelURL != "" {
		parsed, err := url.Parse(panelURL)
		if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" || parsed.User != nil {
			panelURL = ""
		} else {
			panelURL = parsed.String()
		}
	}
	return &ConversationNotificationWorker{queue: queue, api: api, gate: gate, panelURL: panelURL, logger: logger, now: time.Now}
}

func (w *ConversationNotificationWorker) Run(ctx context.Context) error {
	if w == nil || w.queue == nil || w.api == nil {
		return errors.New("conversation notification worker is not configured")
	}
	for {
		if ctx.Err() != nil {
			return nil
		}
		delivery, err := w.queue.ClaimDueConversationDelivery(ctx, deliveryLease)
		if errors.Is(err, models.ErrNotFound) {
			if !wait(ctx, conversationNotificationPollInterval) {
				return nil
			}
			continue
		}
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			w.logger.Error("failed to claim curator/admin Telegram notification", "error", err)
			if !wait(ctx, 2*time.Second) {
				return nil
			}
			continue
		}
		w.deliver(ctx, delivery)
	}
}

func (w *ConversationNotificationWorker) deliver(ctx context.Context, delivery models.ConversationDelivery) {
	if delivery.ID <= 0 || delivery.LeaseToken == "" {
		w.logger.Error("conversation owner returned a delivery without a valid lease", "delivery_id", delivery.ID)
		return
	}
	fail := func(code string, delay time.Duration, permanent bool) {
		persistCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := w.queue.FailConversationDelivery(persistCtx, delivery.ID, delivery.LeaseToken, code, delay, permanent); err != nil {
			w.logger.Error("failed to persist conversation notification failure",
				"delivery_id", delivery.ID, "error_code", code, "error", err)
		}
	}
	complete := func(outcome string, next time.Time) {
		// Preserve the durable send result when cancellation races with the
		// completion request; otherwise the lease expires and the message repeats.
		persistCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := w.queue.CompleteConversationDelivery(persistCtx, delivery.ID, delivery.LeaseToken, outcome, next); err != nil {
			w.logger.Error("failed to complete conversation notification under its lease",
				"delivery_id", delivery.ID, "outcome", outcome, "error", err)
		}
	}
	if delivery.AttemptCount > maxDeliveryAttempts {
		fail("retry_limit_exceeded", 0, true)
		return
	}
	if delivery.PreparationErrorCode != "" {
		fail(delivery.PreparationErrorCode, 0, true)
		return
	}
	authorization, err := w.queue.AuthorizeConversationDelivery(ctx, delivery.ID, delivery.LeaseToken)
	if err != nil {
		if ctx.Err() == nil {
			fail("staff_authorization_check_failed", deliveryBackoff(delivery.AttemptCount), false)
		}
		return
	}
	if !authorization.Current {
		complete("cancelled", time.Time{})
		return
	}
	delivery.RecipientChatID = authorization.RecipientChatID
	delivery.NotificationsEnabled = authorization.NotificationsEnabled
		delivery.QuietHoursEnabled = authorization.QuietHoursEnabled
	delivery.Timezone = authorization.Timezone
	delivery.QuietStart = authorization.QuietStart
	delivery.QuietEnd = authorization.QuietEnd
	if delivery.Channel == "curator_unread_reminder" &&
		(!authorization.UnreadMessage || authorization.UnreadReminderIntervalMinutes <= 0) {
		complete("cancelled", time.Time{})
		return
	}
	if (delivery.Channel == "curator_reminder_4h" || delivery.Channel == "curator_reminder_24h") &&
		(!authorization.RemindersEnabled || !delivery.ReminderEnabled) {
		complete("cancelled", time.Time{})
		return
	}
	if delivery.RecipientChatID <= 0 {
		fail("staff_telegram_not_linked", 0, true)
		return
	}
	now := time.Now
	if w.now != nil {
		now = w.now
	}
	curatorNotification := delivery.Channel == "curator_telegram" ||
		delivery.Channel == "curator_transfer" ||
		delivery.Channel == "curator_reminder_4h" ||
		delivery.Channel == "curator_reminder_24h" ||
		delivery.Channel == "curator_unread_reminder"
	if curatorNotification {
		if !delivery.NotificationsEnabled {
			complete("deferred", now().Add(15*time.Minute))
			return
		}
		if delivery.QuietHoursEnabled {
			nextAllowed, err := nextAllowedNotificationTime(now(), delivery.Timezone, delivery.QuietStart, delivery.QuietEnd)
			if err != nil {
				fail("invalid_notification_timezone", 0, true)
				return
			}
			if nextAllowed.After(now()) {
				complete("deferred", nextAllowed)
				return
			}
		}
	}
	message, markup := w.buildMessage(delivery)
	if message == "" {
		fail("unsupported_notification_channel", 0, true)
		return
	}
	err = w.gate.Do(ctx, func() error {
		if markup != nil {
			_, sendErr := w.api.SendMessageWithKeyboard(ctx, delivery.RecipientChatID, message, markup)
			return sendErr
		}
		return w.api.SendMessage(ctx, delivery.RecipientChatID, message)
	})
	if err == nil {
		complete("sent", time.Time{})
		return
	}
	if ctx.Err() != nil {
		return
	}
	code, permanent, retryAfter := classifyDeliveryError(err)
	if delivery.AttemptCount >= maxDeliveryAttempts {
		fail("retry_limit_exceeded", 0, true)
		return
	}
	if retryAfter <= 0 {
		retryAfter = deliveryBackoff(delivery.AttemptCount)
	}
	fail(code, retryAfter, permanent)
	if permanent {
		w.logger.Warn("conversation notification permanently rejected by Telegram",
			"delivery_id", delivery.ID, "error_code", code, "error_kind", telegram.ClassifyError(err))
	} else {
		w.logger.Warn("conversation notification will be retried",
			"delivery_id", delivery.ID, "error_code", code, "retry_after", retryAfter,
			"error_kind", telegram.ClassifyError(err))
	}
}

func (w *ConversationNotificationWorker) buildMessage(delivery models.ConversationDelivery) (string, *telegram.InlineKeyboardMarkup) {
	conversationLink := conversationURL(w.panelURL, delivery.ConversationID)
	var message string
	switch delivery.Channel {
	case "curator_telegram":
		message = formatCuratorNotification(delivery, conversationLink != "")
	case "curator_transfer":
		message = formatCuratorTransfer(delivery)
	case "curator_unread_reminder":
		message = formatCuratorUnreadReminder(delivery)
	case "curator_reminder_4h", "curator_reminder_24h":
		message = formatCuratorReminder(delivery)
	case "admin_escalation":
		message = formatAdminEscalation(delivery)
	default:
		return "", nil
	}
	if conversationLink != "" && (delivery.Channel == "curator_telegram" || delivery.Channel == "curator_transfer" ||
		delivery.Channel == "curator_reminder_4h" || delivery.Channel == "curator_reminder_24h" ||
		delivery.Channel == "curator_unread_reminder" || delivery.Channel == "admin_escalation") {
		markup := &telegram.InlineKeyboardMarkup{InlineKeyboard: [][]telegram.InlineKeyboardButton{{
			{Text: "Открыть диалог", URL: conversationLink},
		}}}
		return message, markup
	}
	return message, nil
}
