package telegrambot

import (
	"context"
	"errors"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

func (b *NotificationBot) processCallbackQuery(ctx context.Context, callback *CallbackQuery) bool {
	if callback == nil || callback.ID == "" || callback.From == nil || callback.From.ID <= 0 ||
		callback.Message == nil || callback.Message.Chat.ID <= 0 {
		if callback != nil && callback.ID != "" {
			return b.answerCallback(ctx, callback.ID, "Откройте настройки в личном чате с ботом.")
		}
		return true
	}
	chatID := callback.Message.Chat.ID
	if chatID != callback.From.ID || (callback.Message.Chat.Type != "" && callback.Message.Chat.Type != "private") {
		return b.answerCallback(ctx, callback.ID, "Настройки доступны только в личном чате.")
	}

	account, err := b.staffTelegram.FindByTelegramID(ctx, callback.From.ID)
	if errors.Is(err, domain.ErrNotFound) {
		return b.answerCallback(ctx, callback.ID, "Сначала привяжите Telegram в личном кабинете.")
	}
	if err != nil {
		b.logger.Error("не удалось проверить сотрудника при изменении настроек уведомлений", "telegram_user_id", callback.From.ID, "error", err)
		return false
	}
	if account.AccountStatus != "active" || (!account.IsCurator && !account.IsAdministrator) {
		return b.answerCallback(ctx, callback.ID, "Учётная запись неактивна или роль сотрудника отозвана.")
	}

	if callback.Data == "unread:settings" {
		interval, err := b.staffTelegram.GetUnreadMessageReminderInterval(ctx, account.StaffID)
		if err != nil {
			b.logger.Error("не удалось получить интервал повторных уведомлений", "staff_id", account.StaffID, "error", err)
			return false
		}
		if !b.editReminderSettings(ctx, chatID, callback.Message.MessageID, account.StaffID, interval) {
			return false
		}
		return b.answerCallback(ctx, callback.ID, "Настройки уведомлений")
	}

	interval, ok := unreadReminderIntervalForCallback(callback.Data)
	if !ok {
		return b.answerCallback(ctx, callback.ID, "Неизвестный вариант настройки. Откройте /settings.")
	}
	if err := b.staffTelegram.SetUnreadMessageReminderInterval(ctx, account.StaffID, interval); err != nil {
		if errors.Is(err, domain.ErrInvalidInput) || errors.Is(err, domain.ErrInvalidState) {
			return b.answerCallback(ctx, callback.ID, "Изменение настройки недоступно.")
		}
		b.logger.Error("не удалось сохранить интервал повторных уведомлений", "staff_id", account.StaffID, "interval_minutes", interval, "error", err)
		return false
	}
	if !b.editReminderSettings(ctx, chatID, callback.Message.MessageID, account.StaffID, interval) {
		return false
	}
	return b.answerCallback(ctx, callback.ID, "Настройки сохранены")
}

func unreadReminderIntervalForCallback(data string) (int, bool) {
	switch data {
	case "unread:60":
		return 60, true
	case "unread:120":
		return 120, true
	case "unread:360":
		return 360, true
	case "unread:1440":
		return 1440, true
	case "unread:0":
		return 0, true
	default:
		return 0, false
	}
}

func (b *NotificationBot) answerCallback(ctx context.Context, callbackID, message string) bool {
	if err := b.api.AnswerCallbackQuery(ctx, callbackID, message); err != nil {
		b.logger.Warn("не удалось подтвердить нажатие настройки уведомлений", "error_kind", classifyTelegramAPIError(err), "error", err)
		return isFatalAPIError(err)
	}
	return true
}
