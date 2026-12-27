package telegrambot

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/Quantum103/Tele_arch/lessons_bot/internal/models"
)

const (
	studentDeliveryPollInterval = time.Second
	studentDeliveryLease = 2 * time.Minute
	studentDeliveryMaxAttempts = 12
	studentLessonModeDeliveryDelay = time.Minute
)

type studentDeliveryQueue interface {
	ClaimStudentDelivery(context.Context, int) (models.StudentDelivery, error)
	AuthorizeStudentDelivery(context.Context, int64, string) (models.StudentDeliveryAuthorization, error)
	CancelStudentDelivery(context.Context, int64, string) error
	MarkStudentDeliverySent(context.Context, int64, string) error
	ScheduleStudentDeliveryRetry(context.Context, int64, string, string, int) error
	MarkStudentDeliveryFailed(context.Context, int64, string, string) error
	DeferStudentDelivery(context.Context, int64, string, time.Time) error
}

// StudentDeliveryWorker only delivers curator replies to student Telegram chats.
// Staff notifications and staff-event delivery remain owned by notifications_bot.
type StudentDeliveryWorker struct {
	queue studentDeliveryQueue
	api TelegramAPI
	logger *slog.Logger
}

func NewStudentDeliveryWorker(queue studentDeliveryQueue, api TelegramAPI, logger *slog.Logger) *StudentDeliveryWorker {
	if logger == nil {
		logger = slog.Default()
	}
	return &StudentDeliveryWorker{queue: queue, api: api, logger: logger}
}

func (w *StudentDeliveryWorker) Run(ctx context.Context) error {
	if w == nil || w.queue == nil || w.api == nil {
		return errors.New("student delivery queue or Telegram API is not configured")
	}
	w.logger.Info("student Telegram delivery worker started", "lease_seconds", int(studentDeliveryLease.Seconds()))
	for ctx.Err() == nil {
		delivery, err := w.queue.ClaimStudentDelivery(ctx, int(studentDeliveryLease.Seconds()))
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			if errors.Is(err, models.ErrNotFound) {
				if !wait(ctx, studentDeliveryPollInterval) {
					return nil
				}
			} else {
				w.logger.Warn("failed to claim student Telegram delivery", "error", err)
				if !wait(ctx, 3*time.Second) {
					return nil
				}
			}
			continue
		}
		w.process(ctx, delivery)
	}
	return nil
}

func (w *StudentDeliveryWorker) process(ctx context.Context, delivery models.StudentDelivery) {
	if delivery.ID <= 0 || delivery.RecipientChatID <= 0 || delivery.LeaseToken == "" {
		w.fail(delivery.ID, delivery.LeaseToken, "invalid_student_delivery")
		return
	}
	if delivery.LeaseToken == "" {
		w.logger.Error("student delivery lease token is missing", "delivery_id", delivery.ID)
		return
	}
	authorization, authErr := w.queue.AuthorizeStudentDelivery(ctx, delivery.ID, delivery.LeaseToken)
	if authErr != nil {
		if ctx.Err() == nil && delivery.AttemptCount < studentDeliveryMaxAttempts {
			retryCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if retryErr := w.queue.ScheduleStudentDeliveryRetry(retryCtx, delivery.ID, delivery.LeaseToken, "student_authorization_check_failed", int(studentDeliveryBackoff(delivery.AttemptCount).Seconds())); retryErr != nil {
				w.logger.Error("failed to retry student delivery after authorization error", "delivery_id", delivery.ID, "error", retryErr)
			}
		}
		return
	}
	if !authorization.Current {
		cancelCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := w.queue.CancelStudentDelivery(cancelCtx, delivery.ID, delivery.LeaseToken); err != nil {
			w.logger.Error("failed to cancel student delivery with stale recipient", "delivery_id", delivery.ID, "error", err)
		}
		return
	}
	delivery.RecipientChatID = authorization.RecipientChatID
	if delivery.AttemptCount > studentDeliveryMaxAttempts {
		w.fail(delivery.ID, delivery.LeaseToken, "retry_limit_exceeded")
		return
	}
	if delivery.PreparationErrorCode != "" {
		w.fail(delivery.ID, delivery.LeaseToken, delivery.PreparationErrorCode)
		w.logger.Warn("student Telegram delivery was rejected during preparation",
			"delivery_id", delivery.ID, "error_code", delivery.PreparationErrorCode)
		return
	}
	// The source worker defers curator replies while the student is on a lesson
	// screen; otherwise the reply may cover the question the student is answering.
	if delivery.StudentInLessonMode {
		deferCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := w.queue.DeferStudentDelivery(deferCtx, delivery.ID, delivery.LeaseToken, time.Now().Add(studentLessonModeDeliveryDelay)); err != nil {
			w.logger.Error("failed to defer curator reply while student is in lesson mode",
				"delivery_id", delivery.ID, "error", err)
		}
		return
	}

	message := formatStudentCuratorReply(delivery)
	markup := keyboard(button("К курсам", "courses"), button("Написать куратору", "chat:start"))
	_, err := w.api.SendMessageWithKeyboard(ctx, delivery.RecipientChatID, message, markup)
	if err == nil {
		writeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if markErr := w.queue.MarkStudentDeliverySent(writeCtx, delivery.ID, delivery.LeaseToken); markErr != nil {
			// Telegram may have accepted the reply before User Service lost the status update.
			w.logger.Error("Telegram accepted curator reply but delivery state could not be committed",
				"delivery_id", delivery.ID, "error", markErr)
		}
		return
	}
	if ctx.Err() != nil {
		return
	}

	errorCode, permanent, retryAfter := classifyStudentDeliveryError(err)
	if permanent {
		w.fail(delivery.ID, delivery.LeaseToken, errorCode)
		w.logger.Warn("Telegram rejected student curator reply permanently",
			"delivery_id", delivery.ID, "error_code", errorCode, "error", err)
		return
	}
	if delivery.AttemptCount >= studentDeliveryMaxAttempts {
		w.fail(delivery.ID, "retry_limit_exceeded")
		return
	}
	if retryAfter <= 0 {
		retryAfter = studentDeliveryBackoff(delivery.AttemptCount)
	}
	retryCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if retryErr := w.queue.ScheduleStudentDeliveryRetry(retryCtx, delivery.ID, delivery.LeaseToken, errorCode, int(retryAfter.Seconds())); retryErr != nil {
		w.logger.Error("failed to schedule student Telegram delivery retry",
			"delivery_id", delivery.ID, "send_error", err, "queue_error", retryErr)
		return
	}
	w.logger.Warn("student Telegram delivery retry scheduled",
		"delivery_id", delivery.ID, "error_code", errorCode, "retry_after", retryAfter, "error", err)
}

func (w *StudentDeliveryWorker) fail(deliveryID int64, leaseToken, code string) {
	if deliveryID <= 0 {
		return
	}
	writeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := w.queue.MarkStudentDeliveryFailed(writeCtx, deliveryID, leaseToken, code); err != nil {
		w.logger.Error("failed to mark student Telegram delivery as failed",
			"delivery_id", deliveryID, "code", code, "error", err)
	}
}

func formatStudentCuratorReply(delivery models.StudentDelivery) string {
	name := strings.Join(strings.Fields(delivery.MessageSenderDisplayName), " ")
	name = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return -1
		}
		return r
	}, name)
	if runes := []rune(name); len(runes) > 64 {
		name = string(runes[:64]) + "…"
	}
	author := "Сообщение от куратора"
	if name != "" {
		author += " — " + name
	}
	body := strings.TrimSpace(delivery.BodyText)
	if body == "" {
		body = "Новое сообщение от координатора."
	}
	return author + ":\n\n" + body
}

func classifyStudentDeliveryError(err error) (errorCode string, permanent bool, retryAfter time.Duration) {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		switch {
		case apiErr.Code == http.StatusTooManyRequests:
			return "telegram_rate_limited", false, apiErr.RetryAfter
		case apiErr.Code == http.StatusForbidden:
			return "telegram_recipient_unavailable", true, 0
		case apiErr.Code == http.StatusBadRequest:
			description := strings.ToLower(apiErr.Description)
			switch {
			case strings.Contains(description, "blocked by the user"),
				strings.Contains(description, "chat not found"),
				strings.Contains(description, "user is deactivated"),
				strings.Contains(description, "can't initiate conversation"),
				strings.Contains(description, "bot was kicked"):
				return "telegram_recipient_unavailable", true, 0
			default:
				return "telegram_rejected_message", true, 0
			}
		case apiErr.Code >= http.StatusInternalServerError:
			return "telegram_server_error", false, 0
		default:
			return "telegram_api_error", false, 0
		}
	}
	// A timeout leaves the send outcome unknown; the retry avoids dropping a reply.
	return "delivery_outcome_unknown", false, 0
}

func studentDeliveryBackoff(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	delay := 5 * time.Second
	for current := 1; current < attempt && delay < 15*time.Minute; current++ {
		delay *= 2
	}
	if delay > 15*time.Minute {
		return 15 * time.Minute
	}
	return delay
}

