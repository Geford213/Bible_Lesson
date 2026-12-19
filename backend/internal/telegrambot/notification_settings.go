package telegrambot

import (
	"context"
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

func unreadReminderSettingsKeyboard(selected int) *InlineKeyboardMarkup {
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
	rows := make([][]InlineKeyboardButton, 0, len(options))
	for _, option := range options {
		label := option.label
		if option.interval == selected {
			label = "✓ " + label
		}
		rows = append(rows, []InlineKeyboardButton{{Text: label, CallbackData: option.data}})
	}
	return &InlineKeyboardMarkup{InlineKeyboard: rows}
}

func (b *NotificationBot) sendReminderSettings(ctx context.Context, chatID, messageID, staffID int64) bool {
	interval, err := b.staffTelegram.GetUnreadMessageReminderInterval(ctx, staffID)
	if err != nil {
		b.logger.Error("не удалось получить настройки повторных уведомлений", "staff_id", staffID, "error", err)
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
		if classifyTelegramAPIError(err) == TelegramErrorMessageUnchanged {
			return true
		}
	} else {
		_, err = b.api.SendMessageWithKeyboard(ctx, chatID, message, markup)
	}
	if err != nil {
		b.logger.Warn("не удалось показать настройки повторных уведомлений", "staff_id", staffID, "error_kind", classifyTelegramAPIError(err), "error", err)
		return isFatalAPIError(err)
	}
	return true
}

func (b *NotificationBot) sendSettingsShortcut(ctx context.Context, chatID int64, message string) bool {
	markup := &InlineKeyboardMarkup{InlineKeyboard: [][]InlineKeyboardButton{{
		{Text: "Настроить повторы уведомлений", CallbackData: "unread:settings"},
	}}}
	if _, err := b.api.SendMessageWithKeyboard(ctx, chatID, message+"\n\nИзменить частоту повторов можно здесь или командой /settings.", markup); err != nil {
		b.logger.Warn("не удалось показать кнопку настроек уведомлений", "telegram_chat_id", chatID, "error_kind", classifyTelegramAPIError(err), "error", err)
		return isFatalAPIError(err)
	}
	return true
}
