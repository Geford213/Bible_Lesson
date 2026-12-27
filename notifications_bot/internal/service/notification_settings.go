package service

import (
	"context"
	"errors"

	"github.com/Quantum103/Tele_arch/notifications_bot/internal/models"
	"github.com/Quantum103/Tele_arch/notifications_bot/internal/telegram"
)

func unreadReminderIntervalLabel(minutes int) string {
	switch minutes {
	case 60:
		return "раз в час"
	case 120:
		return "раз в 2 часа"
	case 360:
		return "раз в 6 часов"
	case 1440:
		return "раз в сутки"
	case 0:
		return "повторы отключены"
	default:
		return "неизвестно"
	}
}

func unreadReminderSettingsKeyboard(selected int) *telegram.InlineKeyboardMarkup {
	options := []struct {
		interval int
		label    string
		data     string
	}{
		{60, "Раз в час", "unread:60"},
		{120, "Раз в 2 часа", "unread:120"},
		{360, "Раз в 6 часов", "unread:360"},
		{1440, "Раз в сутки", "unread:1440"},
		{0, "Отключить повторы", "unread:0"},
	}
	rows := make([][]telegram.InlineKeyboardButton, 0, len(options))
	for _, option := range options {
		label := option.label
		if option.interval == selected {
			label = "✓ " + label
		}
		rows = append(rows, []telegram.InlineKeyboardButton{{Text: label, CallbackData: option.data}})
	}
	return &telegram.InlineKeyboardMarkup{InlineKeyboard: rows}
}

func (b *NotificationBot) sendReminderSettings(ctx context.Context, chatID, messageID, staffID int64) bool {
	interval, err := b.settings.GetUnreadMessageReminderInterval(ctx, staffID)
	if err != nil {
		b.logger.Error("failed to load unread reminder settings", "staff_id", staffID, "error", err)
		return b.send(ctx, chatID, "Не удалось загрузить настройки. Повторите /settings позже.")
	}
	return b.editReminderSettings(ctx, chatID, messageID, staffID, interval)
}

func (b *NotificationBot) editReminderSettings(ctx context.Context, chatID, messageID, staffID int64, interval int) bool {
	message := "Повторные уведомления о непрочитанных сообщениях\n\n" +
		"Первое уведомление о новом сообщении приходит сразу. Затем бот напоминает, пока назначенный куратор не прочитает сообщение в веб-кабинете.\n\n" +
		"Текущий режим: " + unreadReminderIntervalLabel(interval) + ".\n\n" +
		"Настройка влияет только на повторы, а не на первые уведомления."
	markup := unreadReminderSettingsKeyboard(interval)
	var err error
	if messageID > 0 {
		err = b.api.EditMessageText(ctx, chatID, messageID, message, markup)
		if telegram.ClassifyError(err) == telegram.ErrorMessageUnchanged {
			return true
		}
	} else {
		_, err = b.api.SendMessageWithKeyboard(ctx, chatID, message, markup)
	}
	if err != nil {
		b.logger.Warn("failed to display unread reminder settings",
			"staff_id", staffID, "error_kind", telegram.ClassifyError(err), "error", err)
		return telegram.IsFatalError(err)
	}
	return true
}

func (b *NotificationBot) sendSettingsShortcut(ctx context.Context, chatID int64, message string) bool {
	markup := &telegram.InlineKeyboardMarkup{InlineKeyboard: [][]telegram.InlineKeyboardButton{{
		{Text: "Настроить повторы уведомлений", CallbackData: "unread:settings"},
	}}}
	if _, err := b.api.SendMessageWithKeyboard(ctx, chatID, message+"\n\nИзменить частоту повторов можно здесь или командой /settings.", markup); err != nil {
		b.logger.Warn("failed to display notification settings shortcut",
			"telegram_chat_id", chatID, "error_kind", telegram.ClassifyError(err), "error", err)
		return telegram.IsFatalError(err)
	}
	return true
}

func (b *NotificationBot) processCallbackQuery(ctx context.Context, callback *telegram.CallbackQuery) bool {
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
	if errors.Is(err, models.ErrNotFound) {
		return b.answerCallback(ctx, callback.ID, "Сначала привяжите Telegram в личном кабинете.")
	}
	if err != nil {
		b.logger.Error("failed to verify staff account while changing notification settings",
			"telegram_user_id", callback.From.ID, "error", err)
		return false
	}
	if account.AccountStatus != "active" || !account.HasStaffRole() {
		return b.answerCallback(ctx, callback.ID, "Учётная запись неактивна или роль сотрудника отозвана.")
	}
	if callback.Data == "unread:settings" {
		interval, err := b.settings.GetUnreadMessageReminderInterval(ctx, account.StaffID)
		if err != nil {
			b.logger.Error("failed to read unread reminder interval", "staff_id", account.StaffID, "error", err)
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
	if err := b.settings.SetUnreadMessageReminderInterval(ctx, account.StaffID, interval); err != nil {
		if errors.Is(err, models.ErrInvalidInput) || errors.Is(err, models.ErrInvalidState) {
			return b.answerCallback(ctx, callback.ID, "Изменение настройки недоступно.")
		}
		b.logger.Error("failed to persist unread reminder interval",
			"staff_id", account.StaffID, "interval_minutes", interval, "error", err)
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
		b.logger.Warn("failed to acknowledge notification settings callback",
			"error_kind", telegram.ClassifyError(err), "error", err)
		return telegram.IsFatalError(err)
	}
	return true
}
