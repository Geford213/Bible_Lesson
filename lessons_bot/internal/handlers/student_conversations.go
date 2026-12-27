package telegrambot

import (
	"context"
	"errors"
	models "github.com/Quantum103/Tele_arch/lessons_bot/internal/models"
)

func (b *Bot) startStudentChat(ctx context.Context, chatID, messageID int64, student models.Student) bool {
	if b.conversations == nil {
		b.render(ctx, chatID, messageID, "Общение с координатором пока недоступно. Попробуйте позже.", keyboard(button("К курсам", "courses")))
		return true
	}
	if err := b.conversations.SetStudentChatMode(ctx, student.ID, true); err != nil {
		b.logger.Error("не удалось включить режим общения", "student_id", student.ID, "error", err)
		b.render(ctx, chatID, messageID, "Не удалось включить режим общения. Попробуйте ещё раз.", keyboard(button("Повторить", "chat:start")))
		return !isRetryableUpdateError(err)
	}
	b.render(ctx, chatID, messageID,
		"Режим общения с координатором включён.\n\nНапишите сообщение следующим сообщением. Если за вами уже закреплён координатор, сообщение будет направлено ему. Если действующего назначения ещё нет, система подберёт доступного координатора с подключённым Telegram и наименьшей нагрузкой. Выбранный режим прохождения курса не изменится.\n\nЧтобы посмотреть предыдущие сообщения, нажмите «История переписки». Чтобы вернуться к прохождению курсов, нажмите кнопку ниже или отправьте /cancel.",
		markup([][]InlineKeyboardButton{
			{button("История переписки", "chat:history")},
			{button("Вернуться к прохождению курсов", "chat:cancel")},
		}))
	return true
}

func (b *Bot) handleStudentConversationText(ctx context.Context, student models.Student, message Message, bodyText string) bool {
	saved, err := b.conversations.CreateStudentMessage(ctx, models.CreateStudentConversationMessageParams{
		StudentID: student.ID, TelegramChatID: message.Chat.ID,
		TelegramMessageID: message.MessageID, BodyText: bodyText,
	})
	if errors.Is(err, models.ErrInvalidState) {
		// Не удаляем текст и не подтверждаем как отправленный: он остаётся в истории Telegram-чата.
		b.send(ctx, message.Chat.ID, "Сейчас нет доступного координатора с подключённым Telegram. Сообщение НЕ отправлено и не сохранено. Оно остаётся в истории этого Telegram-чата: попробуйте отправить его позже.")
		return true
	}
	if errors.Is(err, models.ErrInvalidInput) {
		b.send(ctx, message.Chat.ID, "Сообщение не отправлено: допустимая длина — до 4000 символов. Сократите текст и отправьте его ещё раз.")
		return true
	}
	if err != nil {
		b.logger.Error("не удалось сохранить сообщение ученика", "student_id", student.ID, "telegram_message_id", message.MessageID, "error", err)
		return false
	}
	if saved.Replayed {
		b.send(ctx, message.Chat.ID, "Это сообщение уже принято и сохранено. Координатор увидит его в диалоге.")
	} else {
		b.send(ctx, message.Chat.ID, "Сообщение сохранено и передано координатору. Он обязательно вам ответит.")
	}
	return true
}
