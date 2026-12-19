package telegrambot

import (
	"context"
	"fmt"
	"strings"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/service"
)

func (b *Bot) showQuestion(ctx context.Context, chatID, studentID, messageID, enrollmentID, courseID int64) {
	if current, ok := b.learning.(interface {
		OpenCurrentQuestion(context.Context, int64, int64, int64) (service.NavigationState, error)
	}); ok {
		nav, err := current.OpenCurrentQuestion(ctx, studentID, enrollmentID, 0)
		if err != nil {
			b.logger.Error("не удалось восстановить сохранённый вопрос", "student_id", studentID, "enrollment_id", enrollmentID, "error", err)
			b.render(ctx, chatID, messageID, "Сохранённый вопрос больше недоступен. Откройте каталог курсов.", keyboard(button("К курсам", "courses")))
			return
		}
		b.renderQuestion(ctx, chatID, studentID, messageID, nav, nil, courseID)
		return
	}

	progress, err := b.learning.GetProgress(ctx, studentID, enrollmentID)
	if err != nil {
		b.logger.Error("не удалось восстановить прогресс вопроса", "student_id", studentID, "enrollment_id", enrollmentID, "error", err)
		b.render(ctx, chatID, messageID, "Не удалось восстановить прогресс. Откройте урок из каталога.", keyboard(button("К курсам", "courses")))
		return
	}
	if progress.Enrollment.CurrentQuestionID == nil {
		b.render(ctx, chatID, messageID, "У текущего прохождения нет сохранённой позиции. Откройте урок из списка.", keyboard(button("К курсам", "courses")))
		return
	}
	nav, err := b.learning.OpenQuestion(ctx, studentID, enrollmentID, *progress.Enrollment.CurrentQuestionID)
	if err != nil {
		b.logger.Error("не удалось загрузить сохранённый вопрос", "student_id", studentID, "enrollment_id", enrollmentID, "error", err)
		b.render(ctx, chatID, messageID, "Сохранённый вопрос больше недоступен. Откройте каталог курсов.", keyboard(button("К курсам", "courses")))
		return
	}
	b.renderQuestion(ctx, chatID, studentID, messageID, nav, nil, courseID)
}

func (b *Bot) renderQuestion(ctx context.Context, chatID, studentID, messageID int64, state service.NavigationState, lesson *domain.Lesson, contextCourseID int64) {
	b.renderQuestionWithNotice(ctx, chatID, studentID, messageID, state, lesson, contextCourseID, "")
}

func (b *Bot) renderQuestionWithNotice(ctx context.Context, chatID, studentID, messageID int64, state service.NavigationState, lesson *domain.Lesson, contextCourseID int64, notice string) {
	if b.conversations != nil {
		if err := b.conversations.SetStudentLessonMode(ctx, studentID, true); err != nil {
			b.logger.Error("не удалось сохранить экран прохождения урока", "student_id", studentID, "error", err)
			b.render(ctx, chatID, messageID, "Не удалось сохранить состояние прохождения. Попробуйте открыть урок ещё раз.", keyboard(button("К курсам", "courses")))
			return
		}
	}
	key := answerStateKey{studentID: studentID, enrollmentID: state.Progress.Enrollment.ID, questionID: state.Question.ID}
	b.renderQuestionMode(ctx, chatID, studentID, messageID, state, lesson, contextCourseID, b.isChoiceEditing(key), notice)
}

func (b *Bot) renderQuestionMode(ctx context.Context, chatID, studentID, messageID int64, state service.NavigationState, lesson *domain.Lesson, contextCourseID int64, choiceEditing bool, notice string) {
	if lesson == nil {
		if metadata, ok := b.catalog.(interface {
			GetLesson(context.Context, int64) (domain.Lesson, error)
		}); ok {
			value, err := metadata.GetLesson(ctx, state.Progress.Enrollment.LessonID)
			if err == nil {
				lesson = &value
			}
		} else if detail, err := b.catalog.GetLessonDetail(ctx, state.Progress.Enrollment.LessonID); err == nil {
			lesson = &detail.Lesson
		}
	}
	courseTitle := "Курс"
	courseID := int64(0)
	if lesson != nil {
		if strings.TrimSpace(lesson.CourseTitle) != "" {
			courseTitle = lesson.CourseTitle
		} else if strings.TrimSpace(lesson.Title) != "" {
			courseTitle = lesson.Title
		}
		courseID = lesson.CourseID
	}
	if contextCourseID > 0 {
		courseID = contextCourseID
	}

	progress := state.Progress
	question := state.Question
	number := question.QuestionNumber
	if number <= 0 {
		number = 1
	}
	total := progress.TotalQuestions
	if total <= 0 {
		total = number
	}

	message := newTelegramHTMLBuilder(3800)
	if strings.TrimSpace(notice) != "" {
		message.text(notice + "\n\n")
	}
	message.text(fmt.Sprintf("%s\n⚪️ Задание: %d / %d\n\n", truncate(courseTitle, 180), number, total))
	message.raw("❕<b>ВОПРОС</b>\n")
	message.text("- " + question.Prompt)

	for _, passage := range question.BiblePassages {
		if passage.PassageText != nil && strings.TrimSpace(*passage.PassageText) != "" {
			message.text("\n\n• Прочтите Библейский текст:\n\n")
			message.raw("<pre>")
			message.text(truncate(*passage.PassageText, 1400))
			message.raw("</pre>")
			message.text("\n\n" + biblePassageReference(passage))
		} else {
			message.text("\n\n" + biblePassageReference(passage))
		}
	}

	chapterLinks, chapterNotice := b.chapterTelegraphLinks(ctx, question.BiblePassages)
	for _, chapterLink := range chapterLinks {
		message.raw("\n\n")
		message.raw(chapterLink)
	}
	if chapterNotice != "" {
		message.text("\n\n" + chapterNotice)
	}

	var rows [][]InlineKeyboardButton

	key := answerStateKey{studentID: studentID, enrollmentID: progress.Enrollment.ID, questionID: question.ID}
	hasSaved := state.SavedAnswer != nil
	isChoice := question.AnswerType == "single_choice" || question.AnswerType == "multiple_choice"
	showOptions := isChoice && (!hasSaved || choiceEditing)

	switch question.AnswerType {
	case "text":
		if hasSaved {
			message.text("\n\n💬 Ваш сохранённый ответ:\n" + truncate(state.SavedAnswer.AnswerText, 650))
			if progress.Enrollment.Mode == "curator" {
				message.text("\n\n✅ Ответ сохранён. После отправки урока координатор просмотрит все ваши ответы.")
			} else {
				message.text("\n\n✅ Ответ сохранён. Автоматическая проверка пока не выполнена. Отправьте новый текст, чтобы изменить ответ.")
			}
		} else {
			message.text("\n\n🖊️ Отправьте ответ следующим сообщением:")
		}
	case "single_choice", "multiple_choice":
		if showOptions {
			if len(question.Options) == 0 {
				message.text("\n\nДля этого вопроса пока нет доступных вариантов ответа.")
			} else if question.AnswerType == "single_choice" {
				message.text("\n\nВыберите один вариант ответа:")
			} else {
				message.text("\n\nОтметьте подходящие варианты и нажмите «Подтвердить выбор»:")
			}
			selected := b.multiDraftSelection(key)
			if question.AnswerType == "single_choice" && hasSaved {
				selected = append([]int64(nil), state.SavedAnswer.SelectedOptionIDs...)
			}
			selectedSet := make(map[int64]struct{}, len(selected))
			for _, id := range selected {
				selectedSet[id] = struct{}{}
			}
			for _, option := range question.Options {
				label := option.Text
				if _, ok := selectedSet[option.ID]; ok {
					label = "✅ " + label
				} else if question.AnswerType == "multiple_choice" {
					label = "☐ " + label
				}
				if question.AnswerType == "single_choice" {
					rows = append(rows, []InlineKeyboardButton{button(label, fmt.Sprintf("p:%d:%d:%d", progress.Enrollment.ID, question.ID, option.ID))})
				} else {
					desiredSelected := "1"
					if _, isSelected := selectedSet[option.ID]; isSelected {
						desiredSelected = "0"
					}
					rows = append(rows, []InlineKeyboardButton{button(label, fmt.Sprintf("t:%d:%d:%d:%s", progress.Enrollment.ID, question.ID, option.ID, desiredSelected))})
				}
			}
			if question.AnswerType == "multiple_choice" {
				rows = append(rows, []InlineKeyboardButton{button("Подтвердить выбор", fmt.Sprintf("s:%d:%d", progress.Enrollment.ID, question.ID))})
			}
		} else if hasSaved {
			message.text("\n\nСохранённый выбор: " + truncate(optionSummary(question.Options, state.SavedAnswer.SelectedOptionIDs), 650))
			if progress.Enrollment.Mode == "curator" {
				message.text("\n\n✅ Ответ сохранён. После отправки урока координатор просмотрит все ваши ответы.")
			} else {
				message.text("\n\n✅ Ответ сохранён. Автоматическая проверка пока не выполнена.")
			}
			rows = append(rows, []InlineKeyboardButton{button("Изменить ответ", fmt.Sprintf("e:%d:%d", progress.Enrollment.ID, question.ID))})
		}
	default:
		message.text("\n\nЭтот тип вопроса пока не поддерживается ботом.")
	}

	if message.truncated {
		message.raw("\n\n")
		message.text("Сообщение сокращено из-за ограничения Telegram.")
	}
	if progress.PreviousQuestionID != nil {
		rows = append(rows, []InlineKeyboardButton{button("← Назад", navigationCallback("prev", progress.Enrollment.ID, question.ID, courseID))})
	}
	if progress.NextQuestionID != nil {
		next := button("Далее →", navigationCallback("next", progress.Enrollment.ID, question.ID, courseID))
		if len(rows) > 0 && progress.PreviousQuestionID != nil {
			rows[len(rows)-1] = append(rows[len(rows)-1], next)
		} else {
			rows = append(rows, []InlineKeyboardButton{next})
		}
	}
	if progress.Enrollment.Status == "in_progress" && progress.TotalQuestions > 0 &&
		progress.AnsweredQuestions >= progress.TotalQuestions {
		rows = append(rows, []InlineKeyboardButton{{
			Text: map[bool]string{true: "Отправить урок", false: "Завершить урок"}[progress.Enrollment.Mode == "curator"], CallbackData: fmt.Sprintf("lesson:finish:%d", progress.Enrollment.ID),
		}})
	}
	rows = append(rows, []InlineKeyboardButton{button("Связаться с координатором", "chat:start")})
	if courseID > 0 {
		rows = append(rows, []InlineKeyboardButton{button("К урокам", fmt.Sprintf("lessons:%d", courseID))})
	} else {
		rows = append(rows, []InlineKeyboardButton{button("К курсам", "courses")})
	}
	b.renderHTML(ctx, chatID, messageID, strings.ReplaceAll(message.String(), "—", "-"), markup(rows))
}

func optionSummary(options []domain.QuestionOption, selectedIDs []int64) string {
	selected := make(map[int64]struct{}, len(selectedIDs))
	for _, id := range selectedIDs {
		selected[id] = struct{}{}
	}
	labels := make([]string, 0, len(selectedIDs))
	for _, option := range options {
		if _, ok := selected[option.ID]; ok {
			labels = append(labels, option.Text)
		}
	}
	if len(labels) == 0 {
		return "варианты не найдены"
	}
	return strings.Join(labels, "; ")
}
