package telegrambot

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"unicode/utf8"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/service"
)

func (b *Bot) finishLesson(ctx context.Context, chatID, studentID, messageID, enrollmentID int64) bool {
	progress, err := b.learning.GetProgress(ctx, studentID, enrollmentID)
	if err != nil {
		b.logger.Warn("не удалось проверить прогресс перед завершением урока", "student_id", studentID, "enrollment_id", enrollmentID, "error", err)
		b.showStaleCallback(ctx, chatID, studentID, messageID)
		return !isRetryableUpdateError(err)
	}
	if progress.Enrollment.Status != "in_progress" {
		if progress.Enrollment.Status == "completed" && b.conversations != nil {
			if err := b.conversations.SetStudentLessonMode(ctx, studentID, false); err != nil {
				b.logger.Warn("не удалось закрыть режим прохождения после повторного завершения урока", "student_id", studentID, "error", err)
				return !isRetryableUpdateError(err)
			}
		}
		b.showCourses(ctx, chatID, studentID, messageID, "Это прохождение уже не активно. Выберите следующий урок.")
		return true
	}
	if progress.TotalQuestions == 0 || progress.AnsweredQuestions < progress.TotalQuestions {
		if progress.Enrollment.CurrentQuestionID != nil {
			b.showQuestion(ctx, chatID, studentID, messageID, enrollmentID, 0)
			return true
		}
		b.render(ctx, chatID, messageID, "Сначала сохраните ответы на все вопросы урока.", keyboard(button("К курсам", "courses")))
		return true
	}
	completed, err := b.learning.CompleteLesson(ctx, studentID, enrollmentID)
	if err != nil {
		b.logger.Warn("не удалось завершить урок", "student_id", studentID, "enrollment_id", enrollmentID, "error", err)
		b.render(ctx, chatID, messageID, "Не удалось завершить урок. Попробуйте ещё раз.", keyboard(button("Повторить завершение", fmt.Sprintf("lesson:finish:%d", enrollmentID)), button("К курсам", "courses")))
		return !isRetryableUpdateError(err)
	}
	if b.conversations != nil {
		if err := b.conversations.SetStudentLessonMode(ctx, studentID, false); err != nil {
			b.logger.Warn("не удалось закрыть режим прохождения после завершения урока", "student_id", studentID, "error", err)
			// Completion is already durable. A redelivery will retry this cleanup
			// through the completed-status branch above.
			return !isRetryableUpdateError(err)
		}
	}
	text := "✅ Урок завершён!\n\nСпасибо за прохождение. Теперь можно выбрать следующий урок или связаться с координатором."
	rows := [][]InlineKeyboardButton{{button("К курсам", "courses")}, {button("Связаться с координатором", "chat:start")}}
	if completed.Mode == "curator" {
		text = "✅ Урок отправлен координатору!\n\nОн больше не отображается среди доступных уроков. Координатор самостоятельно проверит ваши ответы и при необходимости свяжется с вами лично."
		if completed.CourseEnrollmentID != nil {
			if navigator, ok := b.learning.(CourseEnrollmentNavigator); ok {
				lessons, lessonsErr := navigator.CourseLessons(ctx, studentID, *completed.CourseEnrollmentID)
				if lessonsErr == nil {
					for _, lesson := range lessons {
						if lesson.Status != "completed" {
							rows = append([][]InlineKeyboardButton{{button("Продолжить курс", "course:continue")}}, rows...)
							break
						}
					}
				}
			}
		}
	} else {
		if metadata, ok := b.catalog.(interface {
			GetLesson(context.Context, int64) (domain.Lesson, error)
		}); ok {
			if lesson, lessonErr := metadata.GetLesson(ctx, completed.LessonID); lessonErr == nil && lesson.CourseID > 0 {
				rows = append([][]InlineKeyboardButton{{button("К урокам", fmt.Sprintf("lessons:%d", lesson.CourseID))}}, rows...)
			}
		} else if detail, detailErr := b.catalog.GetLessonDetail(ctx, completed.LessonID); detailErr == nil && detail.Lesson.CourseID > 0 {
			rows = append([][]InlineKeyboardButton{{button("К урокам", fmt.Sprintf("lessons:%d", detail.Lesson.CourseID))}}, rows...)
		}
	}
	b.render(ctx, chatID, messageID, text, markup(rows))
	return true
}

func (b *Bot) navigate(ctx context.Context, chatID, studentID, messageID, enrollmentID, expectedQuestionID, courseID int64, direction string) bool {
	step := 1
	if direction == "prev" {
		step = -1
	}
	if navigator, ok := b.learning.(interface {
		NavigateQuestion(context.Context, int64, int64, int64, int) (service.NavigationState, error)
	}); ok {
		state, err := navigator.NavigateQuestion(ctx, studentID, enrollmentID, expectedQuestionID, step)
		if state.StaleCallback {
			b.renderQuestion(ctx, chatID, studentID, messageID, state, nil, courseID)
			return true
		}
		b.clearChoiceState(answerStateKey{studentID: studentID, enrollmentID: enrollmentID, questionID: expectedQuestionID})
		if err != nil {
			if errors.Is(err, domain.ErrNoPreviousQuestion) || errors.Is(err, domain.ErrNoNextQuestion) {
				if state.Question.ID > 0 {
					b.renderQuestion(ctx, chatID, studentID, messageID, state, nil, courseID)
				} else {
					b.showQuestion(ctx, chatID, studentID, messageID, enrollmentID, courseID)
				}
				return true
			}
			b.logger.Warn("не удалось переместиться между вопросами", "student_id", studentID, "enrollment_id", enrollmentID, "error", err)
			b.render(ctx, chatID, messageID, "Не удалось открыть вопрос. Попробуйте снова или вернитесь к каталогу.", keyboard(button("К курсам", "courses")))
			return !isRetryableUpdateError(err)
		}
		b.renderQuestion(ctx, chatID, studentID, messageID, state, nil, courseID)
		return true
	}

	progress, err := b.learning.GetProgress(ctx, studentID, enrollmentID)
	if err != nil {
		b.logger.Warn("callback с недоступным прохождением", "student_id", studentID, "enrollment_id", enrollmentID, "error", err)
		b.showStaleCallback(ctx, chatID, studentID, messageID)
		return !isRetryableUpdateError(err)
	}
	if progress.Enrollment.CurrentQuestionID == nil {
		b.showStaleCallback(ctx, chatID, studentID, messageID)
		return true
	}
	if *progress.Enrollment.CurrentQuestionID != expectedQuestionID {
		b.showQuestion(ctx, chatID, studentID, messageID, enrollmentID, courseID)
		return true
	}
	b.clearChoiceState(answerStateKey{studentID: studentID, enrollmentID: enrollmentID, questionID: expectedQuestionID})

	var state service.NavigationState
	if direction == "prev" {
		state, err = b.learning.PreviousQuestion(ctx, studentID, enrollmentID)
	} else {
		state, err = b.learning.NextQuestion(ctx, studentID, enrollmentID)
	}
	if err != nil {
		if errors.Is(err, domain.ErrNoPreviousQuestion) || errors.Is(err, domain.ErrNoNextQuestion) {
			b.showQuestion(ctx, chatID, studentID, messageID, enrollmentID, courseID)
			return true
		}
		b.logger.Warn("не удалось переместиться между вопросами", "student_id", studentID, "enrollment_id", enrollmentID, "error", err)
		b.render(ctx, chatID, messageID, "Не удалось открыть вопрос. Попробуйте снова или вернитесь к каталогу.", keyboard(button("К курсам", "courses")))
		return !isRetryableUpdateError(err)
	}
	b.renderQuestion(ctx, chatID, studentID, messageID, state, nil, courseID)
	return true
}

func (b *Bot) showStaleCallback(ctx context.Context, chatID, studentID, messageID int64) {
	b.showCourses(ctx, chatID, studentID, messageID, "Эта кнопка устарела. Выберите курс из актуального каталога.")
}

func (b *Bot) render(ctx context.Context, chatID, messageID int64, text string, replyMarkup *InlineKeyboardMarkup) {
	if messageID <= 0 {
		sentID, err := b.api.SendMessageWithKeyboard(ctx, chatID, text, replyMarkup)
		if err != nil && ctx.Err() == nil {
			b.logger.Warn("не удалось отправить экран Telegram", "chat_id", chatID, "error", err)
		} else if err == nil {
			b.rememberMainMessage(chatID, sentID)
		}
		return
	}
	if err := b.api.EditMessageText(ctx, chatID, messageID, text, replyMarkup); err == nil || isMessageNotModified(err) {
		b.rememberMainMessage(chatID, messageID)
		return
	} else if ctx.Err() == nil {
		if !isMessageEditUnavailable(err) {
			b.logger.Warn("результат редактирования основного сообщения неоднозначен; повторная отправка подавлена",
				"chat_id", chatID, "message_id", messageID,
				"error_kind", classifyTelegramAPIError(err), "error", err)
			return
		}
		b.logger.Warn("сообщение Telegram нельзя отредактировать; отправляем замену",
			"chat_id", chatID, "message_id", messageID,
			"error_kind", classifyTelegramAPIError(err), "error", err)
		sentID, sendErr := b.api.SendMessageWithKeyboard(ctx, chatID, text, replyMarkup)
		if sendErr != nil && ctx.Err() == nil {
			b.logger.Warn("не удалось отправить новое основное сообщение Telegram",
				"chat_id", chatID, "error_kind", classifyTelegramAPIError(sendErr), "error", sendErr)
		} else if sendErr == nil {
			b.rememberMainMessage(chatID, sentID)
		}
	}
}

// renderHTML keeps formatting confined to question screens. Other bot messages remain plain text.
func (b *Bot) renderHTML(ctx context.Context, chatID, messageID int64, text string, replyMarkup *InlineKeyboardMarkup) {
	api, ok := b.api.(htmlTelegramAPI)
	if !ok {
		b.logger.Error("Telegram API client does not support HTML messages", "chat_id", chatID)
		return
	}
	if messageID <= 0 {
		sentID, err := api.SendHTMLMessageWithKeyboard(ctx, chatID, text, replyMarkup)
		if err != nil && ctx.Err() == nil {
			b.logger.Warn("не удалось отправить HTML-экран Telegram", "chat_id", chatID, "error", err)
		} else if err == nil {
			b.rememberMainMessage(chatID, sentID)
		}
		return
	}
	if err := api.EditHTMLMessageText(ctx, chatID, messageID, text, replyMarkup); err == nil || isMessageNotModified(err) {
		b.rememberMainMessage(chatID, messageID)
		return
	} else if ctx.Err() == nil {
		if !isMessageEditUnavailable(err) {
			b.logger.Warn("результат редактирования HTML-сообщения неоднозначен; повторная отправка подавлена",
				"chat_id", chatID, "message_id", messageID,
				"error_kind", classifyTelegramAPIError(err), "error", err)
			return
		}
		b.logger.Warn("HTML-сообщение Telegram нельзя отредактировать; отправляем замену",
			"chat_id", chatID, "message_id", messageID,
			"error_kind", classifyTelegramAPIError(err), "error", err)
		sentID, sendErr := api.SendHTMLMessageWithKeyboard(ctx, chatID, text, replyMarkup)
		if sendErr != nil && ctx.Err() == nil {
			b.logger.Warn("не удалось отправить новое HTML-сообщение Telegram",
				"chat_id", chatID, "error_kind", classifyTelegramAPIError(sendErr), "error", sendErr)
		} else if sendErr == nil {
			b.rememberMainMessage(chatID, sentID)
		}
	}
}

func keyboard(buttons ...InlineKeyboardButton) *InlineKeyboardMarkup {
	return &InlineKeyboardMarkup{InlineKeyboard: [][]InlineKeyboardButton{buttons}}
}

func markup(rows [][]InlineKeyboardButton) *InlineKeyboardMarkup {
	if len(rows) == 0 {
		return nil
	}
	return &InlineKeyboardMarkup{InlineKeyboard: rows}
}

func button(text, callbackData string) InlineKeyboardButton {
	return InlineKeyboardButton{Text: truncate(text, 60), CallbackData: callbackData}
}

func navigationCallback(direction string, enrollmentID, questionID, courseID int64) string {
	callback := fmt.Sprintf("nav:%s:%d:%d:%d", direction, enrollmentID, questionID, courseID)
	if len(callback) <= 64 {
		return callback
	}
	return fmt.Sprintf("nav:%s:%d:%d", direction, enrollmentID, questionID)
}

func parsePositiveID(value string) (int64, bool) {
	id, err := strconv.ParseInt(value, 10, 64)
	return id, err == nil && id > 0
}

func truncate(value string, maxRunes int) string {
	if utf8.RuneCountInString(value) <= maxRunes {
		return value
	}
	runes := []rune(value)
	if maxRunes <= 1 {
		return "…"
	}
	return string(runes[:maxRunes-1]) + "…"
}

func isMessageNotModified(err error) bool {
	return classifyTelegramAPIError(err) == TelegramErrorMessageUnchanged
}
