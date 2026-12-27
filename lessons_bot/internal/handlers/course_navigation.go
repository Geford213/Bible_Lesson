package telegrambot

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	models "github.com/Quantum103/Tele_arch/lessons_bot/internal/models"
)

func (b *Bot) leaveStudentInteraction(ctx context.Context, studentID int64) error {
	if b.conversations == nil {
		return nil
	}
	if leaver, ok := b.conversations.(interface {
		LeaveStudentInteraction(context.Context, int64) error
	}); ok {
		return leaver.LeaveStudentInteraction(ctx, studentID)
	}

	// Compatibility fallback for conversation providers that do not yet expose
	// the combined operation. Production ConversationService uses one SQL call.
	var failures []error
	if err := b.conversations.SetStudentChatMode(ctx, studentID, false); err != nil {
		failures = append(failures, err)
	}
	if err := b.conversations.SetStudentLessonMode(ctx, studentID, false); err != nil {
		failures = append(failures, err)
	}
	return errors.Join(failures...)
}

func (b *Bot) showCourses(ctx context.Context, chatID, studentID, messageID int64, heading string) {
	if err := b.leaveStudentInteraction(ctx, studentID); err != nil {
		b.logger.Warn("не удалось завершить взаимодействие ученика при переходе к каталогу", "student_id", studentID, "error", err)
	}
	b.renderCourses(ctx, chatID, studentID, messageID, heading)
}

func (b *Bot) renderCourses(ctx context.Context, chatID, studentID, messageID int64, heading string) {
	courses, err := b.catalog.ListCourses(ctx)
	if err != nil {
		b.logger.Error("не удалось загрузить каталог курсов", "student_id", studentID, "error", err)
		b.render(ctx, chatID, messageID, "Не удалось загрузить каталог. Попробуйте позже.", keyboard(button("Назад", "home:main")))
		return
	}

	if categoryReader, ok := b.catalog.(interface {
		ListCourseCategories(context.Context) ([]models.CourseCategory, error)
	}); ok {
		categories, categoryErr := categoryReader.ListCourseCategories(ctx)
		if categoryErr != nil {
			b.logger.Error("не удалось загрузить категории курсов", "student_id", studentID, "error", categoryErr)
			b.render(ctx, chatID, messageID, "Не удалось загрузить каталог. Попробуйте позже.", keyboard(button("Назад", "home:main")))
			return
		}
		if len(categories) > 0 {
			rows := make([][]InlineKeyboardButton, 0, len(categories)+1)
			for _, category := range categories {
				label := fmt.Sprintf("%s · %d", category.Title, category.CourseCount)
				rows = append(rows, []InlineKeyboardButton{button(truncate(label, 58), "category:"+strconv.FormatInt(category.ID, 10))})
			}
			headingText := heading
			if headingText == "" {
				headingText = "Сначала выберите категорию курса."
			}
			rows = append(rows, []InlineKeyboardButton{button("Назад", "home:main")})
			b.render(ctx, chatID, messageID, headingText, markup(rows))
			return
		}
	}

	var rows [][]InlineKeyboardButton
	for _, course := range courses {
		rows = append(rows, []InlineKeyboardButton{button(truncate(course.Title, 58), "course:"+strconv.FormatInt(course.ID, 10))})
	}
	text := heading
	if text == "" {
		text = "Выберите курс для изучения Библии."
	}
	if len(courses) == 0 {
		text += "\n\nПока нет опубликованных курсов. Попробуйте позже."
	}
	rows = append(rows, []InlineKeyboardButton{button("Назад", "home:main")})
	b.render(ctx, chatID, messageID, text, markup(rows))
}

func (b *Bot) renderCategoryCourses(ctx context.Context, chatID, studentID, messageID, categoryID int64) {
	categoryReader, ok := b.catalog.(interface {
		ListCourseCategories(context.Context) ([]models.CourseCategory, error)
	})
	if !ok {
		b.showStaleCallback(ctx, chatID, studentID, messageID)
		return
	}
	categories, err := categoryReader.ListCourseCategories(ctx)
	if err != nil {
		b.logger.Error("не удалось загрузить категории курса", "student_id", studentID, "error", err)
		b.render(ctx, chatID, messageID, "Не удалось загрузить категорию. Попробуйте позже.", keyboard(button("К категориям", "courses")))
		return
	}
	var selected *models.CourseCategory
	for index := range categories {
		if categories[index].ID == categoryID {
			selected = &categories[index]
			break
		}
	}
	if selected == nil {
		b.showStaleCallback(ctx, chatID, studentID, messageID)
		return
	}
	courses, err := b.catalog.ListCourses(ctx)
	if err != nil {
		b.logger.Error("не удалось загрузить курсы категории", "student_id", studentID, "category_id", categoryID, "error", err)
		b.render(ctx, chatID, messageID, "Не удалось загрузить курсы. Попробуйте позже.", keyboard(button("К категориям", "courses")))
		return
	}
	rows := make([][]InlineKeyboardButton, 0, len(courses)+1)
	count := 0
	for _, course := range courses {
		if course.CategoryID != categoryID {
			continue
		}
		rows = append(rows, []InlineKeyboardButton{button(truncate(course.Title, 58), "course:"+strconv.FormatInt(course.ID, 10))})
		count++
	}
	message := "Категория: " + truncate(selected.Title, 160) + "\n\nВыберите курс."
	if count == 0 {
		message += "\n\nВ этой категории пока нет опубликованных курсов."
	}
	rows = append(rows, []InlineKeyboardButton{button("К категориям", "courses")})
	b.render(ctx, chatID, messageID, message, markup(rows))
}

func (b *Bot) showLessons(ctx context.Context, chatID, studentID, courseID, messageID int64) {
	if err := b.leaveStudentInteraction(ctx, studentID); err != nil {
		b.logger.Warn("не удалось завершить взаимодействие ученика при открытии уроков", "student_id", studentID, "error", err)
	}
	course, err := b.catalog.GetCourse(ctx, courseID)
	if err != nil {
		if errors.Is(err, models.ErrNotFound) || errors.Is(err, models.ErrInvalidInput) {
			b.render(ctx, chatID, messageID, "Этот курс больше недоступен. Откройте каталог курсов.", keyboard(button("К курсам", "courses")))
			return
		}
		b.logger.Error("не удалось получить курс", "student_id", studentID, "course_id", courseID, "error", err)
		b.render(ctx, chatID, messageID, "Не удалось открыть курс. Попробуйте позже.", keyboard(button("К курсам", "courses")))
		return
	}

	lessons, err := b.catalog.ListCourseLessons(ctx, courseID)
	if err != nil {
		if errors.Is(err, models.ErrNotFound) || errors.Is(err, models.ErrInvalidInput) {
			b.render(ctx, chatID, messageID, "Этот курс больше недоступен. Откройте каталог курсов.", keyboard(button("К курсам", "courses")))
			return
		}
		b.logger.Error("не удалось загрузить уроки курса", "student_id", studentID, "course_id", courseID, "error", err)
		b.render(ctx, chatID, messageID, "Не удалось загрузить уроки. Попробуйте позже.", keyboard(button("К курсам", "courses")))
		return
	}

	hasActiveRun := false
	allRunLessonsCompleted := false
	runBlockedMessage := ""
	if navigator, ok := b.learning.(CourseEnrollmentNavigator); ok {
		active, activeErr := navigator.ActiveCourse(ctx, studentID)
		if activeErr == nil && active.Enrollment.CourseID == courseID {
			hasActiveRun = true
			runLessons, runErr := navigator.CourseLessons(ctx, studentID, active.Enrollment.ID)
			if runErr != nil {
				b.logger.Error("не удалось получить статусы уроков активного курса", "student_id", studentID, "course_enrollment_id", active.Enrollment.ID, "error", runErr)
				b.render(ctx, chatID, messageID, "Не удалось загрузить прогресс курса. Попробуйте позже.", keyboard(button("Продолжить курс", "course:continue")))
				return
			}
			switch active.Enrollment.Status {
			case "awaiting_curator":
				lessons = lessons[:0]
				runBlockedMessage = "Ответы ожидают проверки координатором. Следующие уроки откроются после проверки."
			case "paused":
				lessons = lessons[:0]
				runBlockedMessage = "Курс приостановлен. Нажмите «Продолжить курс», чтобы вернуться к обучению."
			case "in_progress":
				nextLessonID := int64(0)
				for _, runLesson := range runLessons {
					if runLesson.Status != "completed" {
						nextLessonID = runLesson.LessonID
						break
					}
				}
				if nextLessonID == 0 {
					allRunLessonsCompleted = true
					lessons = lessons[:0]
				} else {
					available := lessons[:0]
					for _, lesson := range lessons {
						if lesson.ID == nextLessonID {
							available = append(available, lesson)
							break
						}
					}
					lessons = available
				}
			default:
				lessons = lessons[:0]
				runBlockedMessage = "Сейчас уроки недоступны. Откройте активный курс и продолжите обучение."
			}
		} else if activeErr != nil && !errors.Is(activeErr, models.ErrNotFound) {
			b.logger.Warn("не удалось проверить активный курс перед показом уроков", "student_id", studentID, "course_id", courseID, "error", activeErr)
			b.render(ctx, chatID, messageID, "Не удалось проверить прогресс курса. Попробуйте позже.", keyboard(button("К курсам", "courses")))
			return
		}
	}

	var rows [][]InlineKeyboardButton
	for _, lesson := range lessons {
		title := fmt.Sprintf("%s · %d вопросов", lesson.Title, lesson.QuestionCount)
		rows = append(rows, []InlineKeyboardButton{button(truncate(title, 58), fmt.Sprintf("lesson:%d:%d", courseID, lesson.ID))})
	}
	if len(lessons) == 0 {
		rows = append(rows, []InlineKeyboardButton{button("Обновить уроки", "course:"+strconv.FormatInt(courseID, 10))})
	}
	rows = append(rows, []InlineKeyboardButton{button("К курсам", "courses")})
	text := "Курс: " + truncate(course.Title, 180) + "\n\nВыберите урок."
	if len(lessons) == 0 {
		switch {
		case runBlockedMessage != "":
			text = "Курс: " + truncate(course.Title, 180) + "\n\n" + runBlockedMessage
		case allRunLessonsCompleted:
			text = "Курс: " + truncate(course.Title, 180) + "\n\nВы завершили все уроки курса."
		default:
			text = "Курс: " + truncate(course.Title, 180) + "\n\nВ этом курсе пока нет опубликованных уроков."
		}
	} else if hasActiveRun {
		text += "\n\nСледующий урок открыт. Остальные откроются после его завершения."
	}
	b.render(ctx, chatID, messageID, text, markup(rows))
}

func (b *Bot) openLesson(ctx context.Context, chatID, studentID, courseID, lessonID, messageID int64) {
	b.openLessonWithMode(ctx, chatID, studentID, courseID, lessonID, messageID, "ai", false)
}

func (b *Bot) openReferredLesson(ctx context.Context, chatID, studentID, courseID, lessonID, messageID int64) bool {
	b.openLessonWithMode(ctx, chatID, studentID, courseID, lessonID, messageID, "curator", true)
	return true
}

func (b *Bot) openLessonWithMode(
	ctx context.Context,
	chatID, studentID, courseID, lessonID, messageID int64,
	requestedMode string,
	enforceMode bool,
) {
	var lesson models.Lesson
	var err error
	if metadata, ok := b.catalog.(interface {
		GetLessonInCourse(context.Context, int64, int64) (models.Lesson, error)
	}); ok {
		lesson, err = metadata.GetLessonInCourse(ctx, courseID, lessonID)
	} else {
		detail, detailErr := b.catalog.GetLessonDetailInCourse(ctx, courseID, lessonID)
		err = detailErr
		lesson = detail.Lesson
		if lesson.QuestionCount == 0 {
			lesson.QuestionCount = len(detail.Questions)
		}
	}
	if err != nil {
		if errors.Is(err, models.ErrNotFound) || errors.Is(err, models.ErrInvalidInput) {
			b.render(ctx, chatID, messageID, "Этот урок недоступен в выбранном курсе. Откройте список уроков.", keyboard(
				button("К урокам", fmt.Sprintf("lessons:%d", courseID)),
				button("К курсам", "courses"),
			))
			return
		}
		b.logger.Error("не удалось открыть урок из курса", "student_id", studentID, "course_id", courseID, "lesson_id", lessonID, "error", err)
		b.render(ctx, chatID, messageID, "Не удалось открыть урок. Попробуйте позже.", keyboard(button("К урокам", fmt.Sprintf("lessons:%d", courseID))))
		return
	}
	if lesson.QuestionCount == 0 {
		b.render(ctx, chatID, messageID, "Урок «"+truncate(lesson.Title, 150)+"» пока не содержит вопросов.", keyboard(
			button("К урокам", fmt.Sprintf("lessons:%d", courseID)),
			button("К курсам", "courses"),
		))
		return
	}

	var progress models.Progress
	if courseStarter, ok := b.learning.(interface {
		StartCourse(context.Context, int64, int64, string) (models.CourseEnrollmentProgress, error)
		StartLessonForCourse(context.Context, int64, int64, int64, int64) (models.Progress, error)
	}); ok {
		courseRun, startErr := courseStarter.StartCourse(ctx, studentID, courseID, requestedMode)
		if errors.Is(startErr, models.ErrActiveCourse) {
			active := courseRun.Enrollment
			message := fmt.Sprintf(
				"У вас уже начат курс «%s».\n\nПрогресс: %d из %d уроков завершено.\n\nСначала продолжите текущий курс. После его завершения можно будет начать следующий.",
				truncate(active.CourseTitle, 180),
				courseRun.CompletedLessons,
				courseRun.TotalLessons,
			)
			b.render(ctx, chatID, messageID, message, keyboard(
				button("Продолжить текущий курс", fmt.Sprintf("course:%d", active.CourseID)),
				button("К курсам", "courses"),
			))
			return
		}
		if startErr != nil {
			err = startErr
		} else if enforceMode && courseRun.Enrollment.Mode != requestedMode {
			b.render(ctx, chatID, messageID,
				"У вас уже начат этот курс в другом режиме обучения. Мы сохранили текущее прохождение без изменений. После его завершения вы сможете вернуться к приглашению и начать урок с куратором.",
				keyboard(
					button("Продолжить текущий курс", fmt.Sprintf("course:%d", courseRun.Enrollment.CourseID)),
					button("К курсам", "courses"),
				))
			return
		} else {
			progress, err = courseStarter.StartLessonForCourse(
				ctx, studentID, courseRun.Enrollment.ID, courseID, lesson.ID,
			)
		}
	} else {
		progress, err = b.learning.StartLesson(ctx, studentID, lesson.ID, requestedMode)
	}
	if err != nil {
		if errors.Is(err, models.ErrNoCurator) {
			b.render(ctx, chatID, messageID, "Для прохождения с координатором сначала должно быть назначено ответственное лицо. Обратитесь к администратору платформы.", keyboard(
				button("К курсам", "courses"),
			))
			return
		}
		if errors.Is(err, models.ErrLegacyProgress) {
			b.render(ctx, chatID, messageID, "У вас найдено старое незавершённое прохождение, которое нельзя безопасно связать с курсом автоматически. Обратитесь к администратору, чтобы сохранить и восстановить ваш прогресс.", keyboard(
				button("К курсам", "courses"),
			))
			return
		}
		if errors.Is(err, models.ErrNotFound) || errors.Is(err, models.ErrInvalidState) || errors.Is(err, models.ErrInvalidInput) {
			b.render(ctx, chatID, messageID, "Не удалось начать этот урок: он мог стать недоступен. Вернитесь к списку уроков.", keyboard(button("К урокам", fmt.Sprintf("lessons:%d", courseID))))
			return
		}
		b.logger.Error("не удалось начать прохождение урока", "student_id", studentID, "course_id", courseID, "lesson_id", lessonID, "error", err)
		b.render(ctx, chatID, messageID, "Не удалось загрузить состояние урока. Попробуйте ещё раз.", keyboard(button("К урокам", fmt.Sprintf("lessons:%d", courseID))))
		return
	}

	questionID := int64(0)
	if progress.Enrollment.CurrentQuestionID != nil {
		questionID = *progress.Enrollment.CurrentQuestionID
	} else if progress.FirstQuestionID != nil {
		questionID = *progress.FirstQuestionID
	}
	if questionID <= 0 {
		b.render(ctx, chatID, messageID, "В этом уроке пока нет доступных вопросов.", keyboard(
			button("К урокам", fmt.Sprintf("lessons:%d", courseID)),
			button("К курсам", "courses"),
		))
		return
	}
	state, err := b.learning.OpenQuestion(ctx, studentID, progress.Enrollment.ID, questionID)
	if err != nil {
		b.logger.Error("не удалось открыть текущий вопрос", "student_id", studentID, "enrollment_id", progress.Enrollment.ID, "error", err)
		b.render(ctx, chatID, messageID, "Не удалось открыть вопрос. Вернитесь к списку уроков и попробуйте снова.", keyboard(button("К урокам", fmt.Sprintf("lessons:%d", courseID))))
		return
	}
	b.renderQuestion(ctx, chatID, studentID, messageID, state, &lesson, courseID)
}
