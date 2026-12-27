package service

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/Quantum103/Tele_arch/notifications_bot/internal/models"
	"github.com/Quantum103/Tele_arch/notifications_bot/internal/telegram"
)

const staffNotificationPollInterval = time.Second

type StaffEventNotificationQueue interface {
	ClaimDueStaffEventNotification(context.Context, time.Duration) (models.StaffEventNotification, error)
	AuthorizeStaffEventNotification(context.Context, int64, string) (models.StaffNotificationAuthorization, error)
	CompleteStaffEventNotification(context.Context, int64, string, string, time.Time) error
	FailStaffEventNotification(context.Context, int64, string, string, time.Duration, bool) error
}

type StaffNotificationWorker struct {
	queue StaffEventNotificationQueue
	api   telegram.API
	gate  *SendGate
	log   *slog.Logger
	now   func() time.Time
}

func NewStaffNotificationWorker(queue StaffEventNotificationQueue, api telegram.API, gate *SendGate, logger *slog.Logger) *StaffNotificationWorker {
	if logger == nil {
		logger = slog.Default()
	}
	return &StaffNotificationWorker{queue: queue, api: api, gate: gate, log: logger, now: time.Now}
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
		if errors.Is(err, models.ErrNotFound) {
			if !wait(ctx, staffNotificationPollInterval) {
				return nil
			}
			continue
		}
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			w.log.Error("failed to claim staff event notification", "error", err)
			if !wait(ctx, 2*time.Second) {
				return nil
			}
			continue
		}
		w.deliver(ctx, delivery)
	}
}

func (w *StaffNotificationWorker) deliver(ctx context.Context, delivery models.StaffEventNotification) {
	if delivery.ID <= 0 || delivery.LeaseToken == "" {
		w.log.Error("User Service returned a notification without a valid lease", "delivery_id", delivery.ID)
		return
	}
	fail := func(code string, delay time.Duration, permanent bool) {
		persistCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := w.queue.FailStaffEventNotification(persistCtx, delivery.ID, delivery.LeaseToken, code, delay, permanent); err != nil {
			w.log.Error("failed to persist staff notification failure", "delivery_id", delivery.ID, "error_code", code, "error", err)
		}
	}
	complete := func(outcome string, next time.Time) {
		// Telegram may have accepted the send just before shutdown cancellation.
		// Persist the outcome with a short independent deadline to avoid needless
		// lease expiry and duplicate delivery on the next worker start.
		persistCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := w.queue.CompleteStaffEventNotification(persistCtx, delivery.ID, delivery.LeaseToken, outcome, next); err != nil {
			w.log.Error("failed to complete staff notification under its lease", "delivery_id", delivery.ID, "outcome", outcome, "error", err)
		}
	}
	if delivery.AttemptCount > maxDeliveryAttempts {
		fail("retry_limit_exceeded", 0, true)
		return
	}

	authorization, err := w.queue.AuthorizeStaffEventNotification(ctx, delivery.ID, delivery.LeaseToken)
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
	delivery.UnreadMessage = authorization.UnreadMessage
	delivery.UnreadReminderIntervalMinutes = authorization.UnreadReminderIntervalMinutes
	delivery.NotificationsEnabled = authorization.NotificationsEnabled
	delivery.QuietHoursEnabled = authorization.QuietHoursEnabled
	delivery.Timezone = authorization.Timezone
	delivery.QuietStart = authorization.QuietStart
	delivery.QuietEnd = authorization.QuietEnd

	if delivery.EventType == "student_message_received" && delivery.IsUnreadReminder &&
		(!delivery.UnreadMessage || delivery.UnreadReminderIntervalMinutes <= 0) {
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
	message := formatStaffEventNotification(delivery)
	if message == "" {
		fail("unsupported_student_event", 0, true)
		return
	}
	err = w.gate.Do(ctx, func() error {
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
		w.log.Warn("staff notification permanently rejected by Telegram",
			"delivery_id", delivery.ID, "error_code", code, "error_kind", telegram.ClassifyError(err))
	} else {
		w.log.Warn("staff notification will be retried",
			"delivery_id", delivery.ID, "error_code", code, "retry_after", retryAfter,
			"error_kind", telegram.ClassifyError(err))
	}
}
