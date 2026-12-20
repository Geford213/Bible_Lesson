package telegrambot

import (
	"context"
	"strings"
)

func (b *Bot) handleCallback(ctx context.Context, callback CallbackQuery) {
	b.acknowledgeCallback(ctx, callback)
	b.handleCallbackWithUpdateID(ctx, 0, callback)
}

// handleCallbackWithUpdateID performs only the business part. Callback UI
// acknowledgement must happen at the update intake boundary, before queueing.
func (b *Bot) handleCallbackWithUpdateID(ctx context.Context, updateID int64, callback CallbackQuery) bool {
	if callback.From == nil || callback.From.ID <= 0 || callback.Message == nil ||
		callback.Message.Chat.ID <= 0 || callback.Message.Chat.ID != callback.From.ID ||
		(callback.Message.Chat.Type != "" && callback.Message.Chat.Type != "private") {
		return true
	}

	chatID, messageID := callback.Message.Chat.ID, callback.Message.MessageID
	student, err := b.ensureStudent(ctx, *callback.From)
	if err != nil {
		b.logger.Warn("не удалось проверить ученика для callback", "telegram_user_id", callback.From.ID, "error", err)
		b.render(ctx, chatID, messageID, "Не удалось проверить регистрацию. Отправьте /start и попробуйте снова.", keyboard(button("К курсам", "courses")))
		return !isRetryableUpdateError(err)
	}

	parts := strings.Split(callback.Data, ":")
	switch {
	case callback.Data == "home:refresh":
		b.showStudentHome(ctx, chatID, student.ID, messageID, "")
		return true
	case callback.Data == "home:main":
		return b.showMainMenu(ctx, chatID, student.ID, messageID, "")
	case callback.Data == "home:account":
		return b.showStudentCabinet(ctx, chatID, student.ID, messageID)
	case callback.Data == "home:lessons":
		b.showStudentHome(ctx, chatID, student.ID, messageID, "")
		return true
	case callback.Data == "course:continue":
		return b.continueCurrentCourse(ctx, chatID, student.ID, messageID)
	case len(parts) == 4 && parts[0] == "course" && parts[1] == "start":
		courseID, ok := parsePositiveID(parts[3])
		if !ok || (parts[2] != "ai" && parts[2] != "curator") {
			b.showStaleCallback(ctx, chatID, student.ID, messageID)
			return true
		}
		return b.startCourseWithMode(ctx, chatID, student.ID, courseID, messageID, parts[2])
	case callback.Data == "chat:history":
		return b.showStudentConversationHistory(ctx, chatID, student, messageID, 0)
	case len(parts) == 4 && parts[0] == "chat" && parts[1] == "history" && parts[2] == "older":
		beforeMessageID, ok := parsePositiveID(parts[3])
		if !ok {
			b.showStaleCallback(ctx, chatID, student.ID, messageID)
			return true
		}
		return b.showStudentConversationHistory(ctx, chatID, student, messageID, beforeMessageID)
	case callback.Data == "chat:start":
		return b.startStudentChat(ctx, chatID, messageID, student)
	case callback.Data == "chat:cancel":
		if err := b.leaveStudentInteraction(ctx, student.ID); err != nil {
			b.logger.Warn("не удалось завершить взаимодействие ученика из меню общения", "student_id", student.ID, "error", err)
			b.render(ctx, chatID, messageID, "Не удалось выключить режим общения. Попробуйте ещё раз.", keyboard(button("Повторить", "chat:cancel")))
			return !isRetryableUpdateError(err)
		}
		b.renderCourses(ctx, chatID, student.ID, messageID, "Режим общения выключен. Выберите категорию курса, чтобы продолжить обучение.")
		return true
	case callback.Data == "courses":
		b.showCourses(ctx, chatID, student.ID, messageID, "Выберите курс для изучения Библии.")
		return true
	case len(parts) == 2 && parts[0] == "course":
		courseID, ok := parsePositiveID(parts[1])
		if !ok {
			b.showStaleCallback(ctx, chatID, student.ID, messageID)
			return true
		}
		return b.selectCourse(ctx, chatID, student.ID, courseID, messageID)
	case len(parts) == 2 && parts[0] == "lessons":
		courseID, ok := parsePositiveID(parts[1])
		if !ok {
			b.showStaleCallback(ctx, chatID, student.ID, messageID)
			return true
		}
		b.showLessons(ctx, chatID, student.ID, courseID, messageID)
		return true
	case len(parts) == 4 && parts[0] == "lesson" && parts[1] == "referral":
		courseID, okCourse := parsePositiveID(parts[2])
		lessonID, okLesson := parsePositiveID(parts[3])
		if !okCourse || !okLesson {
			b.showStaleCallback(ctx, chatID, student.ID, messageID)
			return true
		}
		return b.openReferredLesson(ctx, chatID, student.ID, courseID, lessonID, messageID)
	case len(parts) == 3 && parts[0] == "lesson" && parts[1] == "finish":
		enrollmentID, ok := parsePositiveID(parts[2])
		if !ok {
			b.showStaleCallback(ctx, chatID, student.ID, messageID)
			return true
		}
		return b.finishLesson(ctx, chatID, student.ID, messageID, enrollmentID)
	case len(parts) == 3 && parts[0] == "lesson":
		courseID, okCourse := parsePositiveID(parts[1])
		lessonID, okLesson := parsePositiveID(parts[2])
		if !okCourse || !okLesson {
			b.showStaleCallback(ctx, chatID, student.ID, messageID)
			return true
		}
		return b.openCourseLesson(ctx, chatID, student.ID, courseID, lessonID, messageID)
	case len(parts) > 0 && (parts[0] == "e" || parts[0] == "p" || parts[0] == "t" || parts[0] == "s" || parts[0] == "pick-edit" || parts[0] == "pick" || parts[0] == "multi-toggle" || parts[0] == "multi-submit"):
		return b.handleAnswerCallback(ctx, updateID, chatID, student.ID, messageID, parts, callback.Message.ReplyMarkup)
	case (len(parts) == 4 || len(parts) == 5) && parts[0] == "nav" && (parts[1] == "prev" || parts[1] == "next"):
		enrollmentID, okEnrollment := parsePositiveID(parts[2])
		expectedQuestionID, okQuestion := parsePositiveID(parts[3])
		courseID := int64(0)
		okCourse := true
		if len(parts) == 5 {
			courseID, okCourse = parsePositiveID(parts[4])
		}
		if !okEnrollment || !okQuestion || !okCourse {
			b.showStaleCallback(ctx, chatID, student.ID, messageID)
			return true
		}
		return b.navigate(ctx, chatID, student.ID, messageID, enrollmentID, expectedQuestionID, courseID, parts[1])
	default:
		b.showStaleCallback(ctx, chatID, student.ID, messageID)
		return true
	}
}
