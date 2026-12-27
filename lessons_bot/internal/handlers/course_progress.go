package telegrambot

import (
	"context"
	"errors"
	"fmt"
	models "github.com/Quantum103/Tele_arch/lessons_bot/internal/models"
)

func (b *Bot) continueCurrentCourse(ctx context.Context, chatID, studentID, messageID int64) bool {
	nav, ok := b.learning.(CourseEnrollmentNavigator)
	if !ok {
		b.showCourses(ctx, chatID, studentID, messageID, "Выберите курс для продолжения.")
		return true
	}
	active, err := nav.ActiveCourse(ctx, studentID)
	if errors.Is(err, models.ErrNotFound) {
		b.showCourses(ctx, chatID, studentID, messageID, "У вас пока нет незавершённого курса. Выберите курс для изучения.")
		return true
	}
	if err != nil {
		b.logger.Error("не удалось восстановить курс для продолжения", "student_id", studentID, "error", err)
		b.render(ctx, chatID, messageID, "Не удалось восстановить курс. Попробуйте ещё раз.", keyboard(button("Повторить", "course:continue")))
		return !isRetryableUpdateError(err)
	}

	run, err := nav.StartCourse(ctx, studentID, active.Enrollment.CourseID, active.Enrollment.Mode)
	if errors.Is(err, models.ErrNoCurator) {
		b.render(ctx, chatID, messageID,
			"Сейчас нет доступного координатора для продолжения курса. Ваш прогресс и выбранный способ обучения сохранены. Попробуйте позже или обратитесь к администратору платформы.",
			keyboard(button("Повторить", "course:continue"), button("К курсам", "courses")))
		return true
	}
	if err != nil {
		b.logger.Error("не удалось продолжить сохранённый курс", "student_id", studentID, "course_id", active.Enrollment.CourseID, "error", err)
		b.render(ctx, chatID, messageID, "Не удалось продолжить курс. Попробуйте ещё раз.", keyboard(button("Повторить", "course:continue")))
		return !isRetryableUpdateError(err)
	}
	return b.openFirstIncompleteLesson(ctx, nav, chatID, studentID, messageID, run, "")
}

func (b *Bot) openFirstIncompleteLesson(
	ctx context.Context,
	nav CourseEnrollmentNavigator,
	chatID, studentID, messageID int64,
	run models.CourseEnrollmentProgress,
	notice string,
) bool {
	lessons, err := nav.CourseLessons(ctx, studentID, run.Enrollment.ID)
	if err != nil {
		b.logger.Error("не удалось получить сохранённые уроки курса", "student_id", studentID, "course_enrollment_id", run.Enrollment.ID, "error", err)
		b.render(ctx, chatID, messageID, "Не удалось загрузить прогресс уроков курса. Попробуйте ещё раз.", keyboard(button("Продолжить курс", "course:continue")))
		return !isRetryableUpdateError(err)
	}
	for _, lesson := range lessons {
		if lesson.Status == "completed" {
			continue
		}
		return b.openCourseRunLesson(ctx, nav, chatID, studentID, messageID, run, lesson, notice)
	}
	message := fmt.Sprintf("Вы завершили все уроки курса „%s“. Теперь можно вернуться в каталог и выбрать следующий курс.", truncate(run.Enrollment.CourseTitle, 180))
	rows := [][]InlineKeyboardButton{
		{button("К курсам", "courses")},
		{button("Главное меню", "home:main")},
	}
	if run.Enrollment.Mode == "curator" {
		message = fmt.Sprintf("✅ Вы отправили все уроки курса „%s“ координатору. Он проверит ответы и при необходимости свяжется с вами лично.", truncate(run.Enrollment.CourseTitle, 180))
		rows = append(rows, []InlineKeyboardButton{button("Связаться с координатором", "chat:start")})
	}
	b.render(ctx, chatID, messageID, message, markup(rows))
	return true
}

func (b *Bot) openCourseRunLesson(
	ctx context.Context,
	nav CourseEnrollmentNavigator,
	chatID, studentID, messageID int64,
	run models.CourseEnrollmentProgress,
	lesson models.CourseEnrollmentLesson,
	notice string,
) bool {
	progress, err := nav.StartLessonForCourse(ctx, studentID, run.Enrollment.ID, run.Enrollment.CourseID, lesson.LessonID)
	if errors.Is(err, models.ErrNoCurator) {
		b.render(ctx, chatID, messageID,
			"Не удалось открыть урок с координатором: активное назначение недоступно. Администратор платформы должен проверить назначение. Режим обучения не изменён.",
			keyboard(button("Повторить", "course:continue")))
		return true
	}
	if errors.Is(err, models.ErrNotFound) || errors.Is(err, models.ErrInvalidState) || errors.Is(err, models.ErrInvalidInput) {
		b.render(ctx, chatID, messageID, "Этот урок больше недоступен в сохранённом прохождении. Обратитесь к администратору платформы.", keyboard(
			button("Продолжить курс", "course:continue"),
			button("К курсам", "courses"),
		))
		return true
	}
	if err != nil {
		b.logger.Error("не удалось восстановить урок курса", "student_id", studentID, "course_enrollment_id", run.Enrollment.ID, "lesson_id", lesson.LessonID, "error", err)
		b.render(ctx, chatID, messageID, "Не удалось открыть урок. Попробуйте ещё раз.", keyboard(button("Повторить", "course:continue")))
		return !isRetryableUpdateError(err)
	}
	questionID := int64(0)
	if progress.Enrollment.CurrentQuestionID != nil {
		questionID = *progress.Enrollment.CurrentQuestionID
	} else if progress.FirstQuestionID != nil {
		questionID = *progress.FirstQuestionID
	}
	if questionID <= 0 {
		b.render(ctx, chatID, messageID, "В этом уроке пока нет доступных вопросов.", keyboard(button("Продолжить курс", "course:continue")))
		return true
	}
	state, err := b.learning.OpenQuestion(ctx, studentID, progress.Enrollment.ID, questionID)
	if err != nil {
		b.logger.Error("не удалось восстановить вопрос курса", "student_id", studentID, "course_enrollment_id", run.Enrollment.ID, "lesson_id", lesson.LessonID, "error", err)
		b.render(ctx, chatID, messageID, "Не удалось открыть сохранённый вопрос. Попробуйте продолжить курс ещё раз.", keyboard(button("Продолжить курс", "course:continue")))
		return !isRetryableUpdateError(err)
	}
	lessonForScreen := models.Lesson{
		ID: lesson.LessonID, CourseID: run.Enrollment.CourseID,
		CourseTitle: run.Enrollment.CourseTitle, Title: lesson.Title,
	}
	b.renderQuestionWithNotice(ctx, chatID, studentID, messageID, state, &lessonForScreen, run.Enrollment.CourseID, notice)
	return true
}

func (b *Bot) openCourseLesson(ctx context.Context, chatID, studentID, courseID, lessonID, messageID int64) bool {
	nav, ok := b.learning.(CourseEnrollmentNavigator)
	if !ok {
		b.openLesson(ctx, chatID, studentID, courseID, lessonID, messageID)
		return true
	}
	active, err := nav.ActiveCourse(ctx, studentID)
	if errors.Is(err, models.ErrNotFound) {
		return b.selectCourse(ctx, chatID, studentID, courseID, messageID)
	}
	if err != nil {
		b.logger.Error("не удалось проверить активный курс перед открытием урока", "student_id", studentID, "course_id", courseID, "error", err)
		b.render(ctx, chatID, messageID, "Не удалось проверить текущее прохождение. Попробуйте ещё раз.", keyboard(button("Продолжить курс", "course:continue")))
		return !isRetryableUpdateError(err)
	}
	if active.Enrollment.CourseID != courseID {
		b.renderActiveCourseBlocked(ctx, chatID, messageID, active)
		return true
	}
	lessons, err := nav.CourseLessons(ctx, studentID, active.Enrollment.ID)
	if err != nil {
		b.logger.Error("не удалось проверить состав активного курса", "student_id", studentID, "course_enrollment_id", active.Enrollment.ID, "error", err)
		b.render(ctx, chatID, messageID, "Не удалось загрузить уроки текущего курса. Попробуйте ещё раз.", keyboard(button("Продолжить курс", "course:continue")))
		return !isRetryableUpdateError(err)
	}
	for _, lesson := range lessons {
		if lesson.LessonID == lessonID {
			if lesson.Status == "completed" {
				b.render(ctx, chatID, messageID, "Этот урок уже завершён. Продолжите курс со следующего доступного урока.", keyboard(button("Продолжить курс", "course:continue")))
				return true
			}
			return b.openCourseRunLesson(ctx, nav, chatID, studentID, messageID, active, lesson, "")
		}
	}
	b.render(ctx, chatID, messageID,
		"Этот урок не входит в сохранённый состав вашего курса. Откройте урок из текущего прохождения.",
		keyboard(button("Продолжить курс", "course:continue")))
	return true
}
