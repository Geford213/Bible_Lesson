package telegrambot

import (
	"context"
	"errors"
	"fmt"
	models "github.com/Quantum103/Tele_arch/lessons_bot/internal/models"
)

// CourseEnrollmentNavigator exposes the Lessons Service HTTP course run workflow.
// The bot deliberately treats it as an optional extension to keep the older
// constructor and test doubles compatible.
type CourseEnrollmentNavigator interface {
	StartCourse(context.Context, int64, int64, string) (models.CourseEnrollmentProgress, error)
	ActiveCourse(context.Context, int64) (models.CourseEnrollmentProgress, error)
	CourseLessons(context.Context, int64, int64) ([]models.CourseEnrollmentLesson, error)
	StartLessonForCourse(context.Context, int64, int64, int64, int64) (models.Progress, error)
}

// showStudentHome restores the student's active course through Lessons Service. The
// Telegram process never keeps the learning mode or course progress in memory.
func (b *Bot) showStudentHome(ctx context.Context, chatID, studentID, messageID int64, greeting string) {
	if err := b.leaveStudentInteraction(ctx, studentID); err != nil {
		b.logger.Warn("не удалось завершить взаимодействие ученика при открытии главного экрана", "student_id", studentID, "error", err)
	}
	nav, ok := b.learning.(CourseEnrollmentNavigator)
	if !ok {
		b.renderCourses(ctx, chatID, studentID, messageID, greeting)
		return
	}

	active, err := nav.ActiveCourse(ctx, studentID)
	if errors.Is(err, models.ErrNotFound) {
		b.renderCourses(ctx, chatID, studentID, messageID, greeting)
		return
	}
	if err != nil {
		b.logger.Error("не удалось восстановить активный курс ученика", "student_id", studentID, "error", err)
		b.render(ctx, chatID, messageID,
			"Не удалось проверить ваше текущее прохождение курса. Попробуйте обновить экран.",
			keyboard(button("Повторить", "home:refresh"), button("Каталог курсов", "courses")))
		return
	}
	b.renderActiveCourse(ctx, chatID, messageID, active, greeting)
}

func (b *Bot) renderActiveCourse(
	ctx context.Context,
	chatID, messageID int64,
	progress models.CourseEnrollmentProgress,
	prefix string,
) {
	enrollment := progress.Enrollment
	mode := "самостоятельно"
	if enrollment.Mode == "curator" {
		mode = "с координатором"
	}
	text := ""
	if prefix != "" {
		text = prefix + "\n\n"
	}
	text += fmt.Sprintf(
		"Ваш текущий курс: „%s“\n\nПрогресс: %d из %d уроков завершено.\nСпособ обучения: %s.\n\nПродолжайте с сохранённого места.",
		truncate(enrollment.CourseTitle, 180),
		progress.CompletedLessons,
		progress.TotalLessons,
		mode,
	)
	b.render(ctx, chatID, messageID, text, markup([][]InlineKeyboardButton{
		{button("Продолжить курс", "course:continue")},
		{button("Каталог курсов", "courses")},
		{button("Главное меню", "home:main")},
	}))
}

func (b *Bot) renderActiveCourseBlocked(
	ctx context.Context,
	chatID, messageID int64,
	progress models.CourseEnrollmentProgress,
) {
	enrollment := progress.Enrollment
	message := fmt.Sprintf(
		"У вас уже есть незавершённый курс „%s“. Сначала завершите его, чтобы перейти к следующему.\n\nПрогресс: %d из %d уроков завершено.",
		truncate(enrollment.CourseTitle, 180),
		progress.CompletedLessons,
		progress.TotalLessons,
	)
	b.render(ctx, chatID, messageID, message, markup([][]InlineKeyboardButton{
		{button("Продолжить текущий курс", "course:continue")},
		{button("К каталогу курсов", "courses")},
		{button("Главное меню", "home:main")},
	}))
}

// selectCourse shows the one-time mode choice only when no course run exists.

func (b *Bot) selectCourse(ctx context.Context, chatID, studentID, courseID, messageID int64) bool {
	nav, ok := b.learning.(CourseEnrollmentNavigator)
	if !ok {
		b.showLessons(ctx, chatID, studentID, courseID, messageID)
		return true
	}
	active, err := nav.ActiveCourse(ctx, studentID)
	if err == nil {
		if active.Enrollment.CourseID != courseID {
			b.renderActiveCourseBlocked(ctx, chatID, messageID, active)
			return true
		}
		b.renderActiveCourse(ctx, chatID, messageID, active, "")
		return true
	}
	if !errors.Is(err, models.ErrNotFound) {
		b.logger.Error("не удалось проверить активный курс перед выбором режима", "student_id", studentID, "course_id", courseID, "error", err)
		b.render(ctx, chatID, messageID, "Не удалось проверить текущее прохождение. Попробуйте ещё раз.", keyboard(
			button("Повторить", fmt.Sprintf("course:%d", courseID)),
			button("К каталогу курсов", "courses"),
		))
		return !isRetryableUpdateError(err)
	}

	course, err := b.catalog.GetCourse(ctx, courseID)
	if err != nil {
		if errors.Is(err, models.ErrNotFound) || errors.Is(err, models.ErrInvalidInput) {
			b.render(ctx, chatID, messageID, "Этот курс больше недоступен. Откройте каталог курсов.", keyboard(button("К курсам", "courses")))
			return true
		}
		b.logger.Error("не удалось получить курс перед выбором режима", "student_id", studentID, "course_id", courseID, "error", err)
		b.render(ctx, chatID, messageID, "Не удалось открыть курс. Попробуйте позже.", keyboard(button("К курсам", "courses")))
		return !isRetryableUpdateError(err)
	}
	lessons, err := b.catalog.ListCourseLessons(ctx, courseID)
	if err != nil {
		b.logger.Error("не удалось проверить уроки перед выбором режима", "student_id", studentID, "course_id", courseID, "error", err)
		b.render(ctx, chatID, messageID, "Не удалось загрузить уроки курса. Попробуйте позже.", keyboard(button("К курсам", "courses")))
		return !isRetryableUpdateError(err)
	}
	if len(lessons) == 0 {
		b.render(ctx, chatID, messageID,
			"Курс: "+truncate(course.Title, 180)+"\n\nВ этом курсе пока нет опубликованных уроков.",
			keyboard(button("К курсам", "courses")))
		return true
	}

	if policyReader, ok := b.students.(interface {
		CourseModePolicy(context.Context, int64) (string, error)
	}); ok {
		policy, policyErr := policyReader.CourseModePolicy(ctx, studentID)
		if policyErr != nil {
			b.logger.Error("не удалось получить политику режима курса", "student_id", studentID, "error", policyErr)
			b.render(ctx, chatID, messageID, "Не удалось проверить способ обучения по вашей ссылке. Попробуйте ещё раз.", keyboard(
				button("Повторить", fmt.Sprintf("course:%d", courseID)),
				button("К курсам", "courses"),
			))
			return !isRetryableUpdateError(policyErr)
		}
		if policy == "curator_only" {
			return b.startCourseWithMode(ctx, chatID, studentID, courseID, messageID, "curator")
		}
	}

	message := fmt.Sprintf(
		"Курс: %s\n\nКак вы хотите проходить этот курс?\n\n⭐ С координатором — человек будет помогать вам и отвечать на вопросы.\n\nСамостоятельно — проходите уроки в своём темпе. Ответы сохраняются автоматически; при сложном вопросе можно связаться с координатором.",
		truncate(course.Title, 180),
	)
	b.render(ctx, chatID, messageID, message, markup([][]InlineKeyboardButton{
		{button("⭐ С координатором", fmt.Sprintf("course:start:curator:%d", courseID))},
		{button("Самостоятельно", fmt.Sprintf("course:start:ai:%d", courseID))},
		{button("К курсам", "courses")},
	}))
	return true
}

func (b *Bot) startCourseWithMode(
	ctx context.Context,
	chatID, studentID, courseID, messageID int64,
	requestedMode string,
) bool {
	nav, ok := b.learning.(CourseEnrollmentNavigator)
	if !ok {
		b.showStaleCallback(ctx, chatID, studentID, messageID)
		return true
	}
	if requestedMode != "ai" && requestedMode != "curator" {
		b.showStaleCallback(ctx, chatID, studentID, messageID)
		return true
	}

	run, err := nav.StartCourse(ctx, studentID, courseID, requestedMode)
	if errors.Is(err, models.ErrNoCurator) {
		// A concurrent AI selection may have won the race. In that case the
		// persisted mode is authoritative and must not be overwritten.
		current, currentErr := nav.ActiveCourse(ctx, studentID)
		if currentErr == nil && current.Enrollment.CourseID == courseID &&
			current.Enrollment.Status == "in_progress" {
			run, err = current, nil
		} else {
			if currentErr != nil && !errors.Is(currentErr, models.ErrNotFound) {
				return !isRetryableUpdateError(currentErr)
			}
			b.render(ctx, chatID, messageID,
				"Сейчас нет доступного координатора с подключённым Telegram. Ваш выбор не изменён: курс не начат, сохранённый режим обучения не изменён. Повторите попытку позже или обратитесь к администратору.",
				markup([][]InlineKeyboardButton{
					{button("Повторить", fmt.Sprintf("course:%d", courseID))},
					{button("К курсам", "courses")},
				}))
			return true
		}
	}
	if errors.Is(err, models.ErrActiveCourse) {
		b.renderActiveCourseBlocked(ctx, chatID, messageID, run)
		return true
	}
	if errors.Is(err, models.ErrLegacyProgress) {
		b.render(ctx, chatID, messageID,
			"Найдено старое незавершённое прохождение, которое нельзя безопасно связать с курсом автоматически. Обратитесь к администратору, чтобы сохранить и восстановить ваш прогресс.",
			keyboard(button("К курсам", "courses")))
		return true
	}
	if err != nil {
		b.logger.Error("не удалось сохранить способ прохождения курса", "student_id", studentID, "course_id", courseID, "error", err)
		b.render(ctx, chatID, messageID, "Не удалось начать курс. Выбор способа обучения не сохранён. Попробуйте ещё раз.", keyboard(
			button("Повторить выбор", fmt.Sprintf("course:%d", courseID)),
			button("К курсам", "courses"),
		))
		return !isRetryableUpdateError(err)
	}

	notice := "✅ Вы выбрали самостоятельное прохождение. Ответы будут сохраняться автоматически, а при сложном вопросе вы сможете связаться с координатором."
	if run.Enrollment.Mode == "curator" {
		notice = "✅ Вы будете проходить этот курс с координатором. Он поможет вам разобраться в сложных моментах и ответит на вопросы."
	}
	return b.openFirstIncompleteLesson(ctx, nav, chatID, studentID, messageID, run, notice)
}
