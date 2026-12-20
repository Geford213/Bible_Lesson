package telegrambot

import (
	"context"
	"strings"
)

func (b *Bot) handleStaffLinkCommand(ctx context.Context, chatID int64, _ User, _ []string) bool {
	b.send(ctx, chatID, "Привязка Telegram сотрудников выполняется только через отдельный бот уведомлений. Откройте настройки Telegram в личном кабинете и используйте выданную там ссылку.")
	return true
}

func (b *Bot) handleChatCommand(ctx context.Context, chatID int64, user User) bool {
	student, err := b.ensureStudent(ctx, user)
	if err != nil {
		b.logger.Warn("не удалось определить ученика для режима общения", "telegram_user_id", user.ID, "error", err)
		b.send(ctx, chatID, "Не удалось проверить регистрацию. Отправьте /start и попробуйте ещё раз.")
		return !isRetryableUpdateError(err)
	}
	return b.startStudentChat(ctx, chatID, 0, student)
}

func (b *Bot) handleCancelCommand(ctx context.Context, chatID int64, user User) bool {
	if b.conversations == nil {
		b.send(ctx, chatID, "Сейчас нет активного действия для отмены.")
		return true
	}
	student, err := b.ensureStudent(ctx, user)
	if err != nil {
		b.logger.Warn("не удалось определить ученика при отмене действия", "telegram_user_id", user.ID, "error", err)
		b.send(ctx, chatID, "Не удалось проверить регистрацию. Отправьте /start и попробуйте снова.")
		return !isRetryableUpdateError(err)
	}
	enabled, err := b.conversations.IsStudentChatMode(ctx, student.ID)
	if err != nil {
		b.logger.Warn("не удалось проверить режим общения при отмене", "student_id", student.ID, "error", err)
		b.send(ctx, chatID, "Не удалось отменить действие из-за временной ошибки. Попробуйте ещё раз.")
		return !isRetryableUpdateError(err)
	}
	if !enabled {
		b.send(ctx, chatID, "Сейчас нет активного действия для отмены.")
		return true
	}
	if err := b.conversations.SetStudentChatMode(ctx, student.ID, false); err != nil {
		b.logger.Error("не удалось отключить режим общения", "student_id", student.ID, "error", err)
		b.send(ctx, chatID, "Не удалось выключить режим общения. Попробуйте ещё раз.")
		return !isRetryableUpdateError(err)
	}
	b.send(ctx, chatID, "Режим общения выключен. Следующие текстовые сообщения будут обрабатываться как ответы на вопросы уроков.")
	return true
}

func (b *Bot) handleStart(ctx context.Context, chatID int64, user User, referralPayload string) bool {
	student, err := b.registerStudent(ctx, user)
	if err != nil {
		b.logger.Error("не удалось зарегистрировать ученика Telegram", "telegram_user_id", user.ID, "error", err)
		b.send(ctx, chatID, "Не удалось завершить регистрацию из-за временной ошибки. Попробуйте ещё раз немного позже.")
		return !isRetryableUpdateError(err)
	}
	if strings.HasPrefix(referralPayload, "l_") {
		referral, notice, ok := b.applyStudentLessonReferral(ctx, student.ID, referralPayload)
		if !ok {
			return false
		}
		b.ensureAutomaticCuratorAssignment(ctx, student.ID)
		if referral.CourseID > 0 && referral.LessonID > 0 {
			return b.showStudentLessonReferralWelcome(ctx, chatID, student.ID, referral)
		}
		return b.showMainMenu(ctx, chatID, student.ID, 0, notice)
	}

	notice := ""
	if referralPayload != "" {
		referralMessage, ok := b.applyStudentReferral(ctx, student.ID, referralPayload)
		notice = referralMessage
		if !ok {
			return false
		}
	}
	b.ensureAutomaticCuratorAssignment(ctx, student.ID)
	return b.showMainMenu(ctx, chatID, student.ID, 0, notice)
}
