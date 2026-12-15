package repository

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestCourseAndLessonDataCannotBeReadOrChangedByAnotherStudent(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	students := NewStudentRepository(pool)
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	first, err := students.Create(ctx, CreateStudentParams{
		TelegramID: time.Now().UnixNano(), DisplayName: "owner-a-" + suffix,
	})
	if err != nil {
		t.Fatalf("создать первого ученика: %v", err)
	}
	second, err := students.Create(ctx, CreateStudentParams{
		TelegramID: time.Now().UnixNano() + 1, DisplayName: "owner-b-" + suffix,
	})
	if err != nil {
		t.Fatalf("создать второго ученика: %v", err)
	}

	var courseID, lessonID, versionID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO courses (slug, title, status, published_at)
		VALUES ($1, 'Курс проверки владельца', 'published', now())
		RETURNING id
	`, "course-owner-"+suffix).Scan(&courseID); err != nil {
		t.Fatalf("создать курс: %v", err)
	}
	if err := pool.QueryRow(ctx, "INSERT INTO lessons DEFAULT VALUES RETURNING id").Scan(&lessonID); err != nil {
		t.Fatalf("создать урок: %v", err)
	}
	if _, err := pool.Exec(ctx,
		"INSERT INTO course_lessons (course_id, lesson_id, position) VALUES ($1, $2, 1)",
		courseID, lessonID,
	); err != nil {
		t.Fatalf("добавить урок в курс: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO lesson_versions (lesson_id, version_number, title, status)
		VALUES ($1, 1, 'Версия проверки владельца', 'draft')
		RETURNING id
	`, lessonID).Scan(&versionID); err != nil {
		t.Fatalf("создать версию урока: %v", err)
	}
	// Two choice questions in the same version make it possible to test that
	// an option ID from another question cannot be substituted in a request.
	var firstChoiceQuestionID, secondChoiceQuestionID int64
	if _, err := pool.Exec(ctx, `
		INSERT INTO lesson_questions (lesson_version_id, question_number, prompt, expected_answer, answer_type)
		VALUES ($1, 1, 'Текстовый вопрос', 'Ответ', 'text')
	`, versionID); err != nil {
		t.Fatalf("создать текстовый вопрос: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO lesson_questions (lesson_version_id, question_number, prompt, expected_answer, answer_type)
		VALUES ($1, 2, 'Первый выбор', 'a', 'single_choice')
		RETURNING id
	`, versionID).Scan(&firstChoiceQuestionID); err != nil {
		t.Fatalf("создать первый вопрос с выбором: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO lesson_questions (lesson_version_id, question_number, prompt, expected_answer, answer_type)
		VALUES ($1, 3, 'Второй выбор', 'b', 'single_choice')
		RETURNING id
	`, versionID).Scan(&secondChoiceQuestionID); err != nil {
		t.Fatalf("создать второй вопрос с выбором: %v", err)
	}
	lessonIDs := []int64{lessonID}
	versionIDs := []int64{versionID}
	var ownOptionID, foreignOptionID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO question_options (question_id, option_key, option_text, sort_order, is_correct)
		VALUES ($1, 'a', 'Вариант первого вопроса', 1, TRUE)
		RETURNING id
	`, firstChoiceQuestionID).Scan(&ownOptionID); err != nil {
		t.Fatalf("создать вариант первого вопроса: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO question_options (question_id, option_key, option_text, sort_order, is_correct)
		VALUES ($1, 'b', 'Вариант второго вопроса', 1, TRUE)
		RETURNING id
	`, secondChoiceQuestionID).Scan(&foreignOptionID); err != nil {
		t.Fatalf("создать вариант второго вопроса: %v", err)
	}
	if _, err := pool.Exec(ctx,
		"UPDATE lesson_versions SET status = 'published', published_at = now() WHERE id = $1",
		versionID,
	); err != nil {
		t.Fatalf("опубликовать версию: %v", err)
	}

	// A second draft version provides a real question ID that does not belong
	// to the lesson version pinned to either student's enrollment.
	var foreignVersionID, foreignQuestionID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO lesson_versions (lesson_id, version_number, title, status)
		VALUES ($1, 2, 'Черновая чужая версия', 'draft')
		RETURNING id
	`, lessonID).Scan(&foreignVersionID); err != nil {
		t.Fatalf("создать чужую версию урока: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO lesson_questions (lesson_version_id, question_number, prompt, expected_answer, answer_type)
		VALUES ($1, 1, 'Вопрос из чужой версии', 'Ответ', 'text')
		RETURNING id
	`, foreignVersionID).Scan(&foreignQuestionID); err != nil {
		t.Fatalf("создать вопрос из чужой версии: %v", err)
	}

	courses := NewCourseEnrollmentRepository(pool)
	firstRun, err := courses.Start(ctx, first.ID, courseID, "ai")
	if err != nil {
		t.Fatalf("создать запуск первого ученика: %v", err)
	}
	secondRun, err := courses.Start(ctx, second.ID, courseID, "ai")
	if err != nil {
		t.Fatalf("создать запуск второго ученика: %v", err)
	}

	// course_enrollment_id is always paired with student_id in read queries.
	if _, err := courses.GetForStudent(ctx, second.ID, firstRun.Enrollment.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("второй ученик прочитал запуск первого ученика: %v", err)
	}
	if _, err := courses.GetLessonForRun(ctx, second.ID, firstRun.Enrollment.ID, lessonIDs[0]); !errors.Is(err, ErrNotFound) {
		t.Fatalf("второй ученик прочитал урок из чужого запуска: %v", err)
	}
	if lessons, err := courses.ListLessons(ctx, second.ID, firstRun.Enrollment.ID); err != nil || len(lessons) != 0 {
		t.Fatalf("чужой запуск вернул уроки: lessons=%+v err=%v", lessons, err)
	}
	if run, err := courses.GetForStudent(ctx, second.ID, secondRun.Enrollment.ID); err != nil || run.Enrollment.StudentID != second.ID {
		t.Fatalf("второй ученик потерял доступ к своему запуску: run=%+v err=%v", run, err)
	}

	enrollments := NewEnrollmentRepository(pool)
	firstLesson, err := enrollments.Start(ctx, StartEnrollmentParams{
		StudentID: first.ID, LessonID: lessonIDs[0], LessonVersionID: versionIDs[0],
		CourseEnrollmentID: firstRun.Enrollment.ID, Mode: "ai",
	})
	if err != nil {
		t.Fatalf("начать урок первому ученику: %v", err)
	}
	_, err = enrollments.Start(ctx, StartEnrollmentParams{
		StudentID: second.ID, LessonID: lessonIDs[0], LessonVersionID: versionIDs[0],
		CourseEnrollmentID: secondRun.Enrollment.ID, Mode: "ai",
	})
	if err != nil {
		t.Fatalf("начать урок второму ученику: %v", err)
	}

	if _, err := enrollments.GetByIDForStudent(ctx, second.ID, firstLesson.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("второй ученик получил чужое прохождение: %v", err)
	}
	if _, err := enrollments.GetProgress(ctx, second.ID, firstLesson.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("второй ученик получил чужой прогресс: %v", err)
	}
	if err := enrollments.SetCurrentQuestion(ctx, second.ID, firstLesson.ID, firstChoiceQuestionID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("второй ученик изменил вопрос в чужом прохождении: %v", err)
	}
	if _, err := enrollments.OpenQuestionPosition(ctx, first.ID, firstLesson.ID, foreignQuestionID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("владелец прохождения открыл вопрос из другой версии: %v", err)
	}
	if err := enrollments.SetCurrentQuestion(ctx, first.ID, firstLesson.ID, foreignQuestionID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("владелец прохождения выбрал вопрос из другой версии: %v", err)
	}
	if _, _, err := enrollments.NavigateQuestion(ctx, second.ID, firstLesson.ID, 0, 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("второй ученик переместил указатель в чужом прохождении: %v", err)
	}
	if _, err := enrollments.Complete(ctx, second.ID, firstLesson.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("второй ученик завершил чужой урок: %v", err)
	}

	answers := NewAnswerRepository(pool)
	if _, err := answers.Submit(ctx, AnswerSubmission{
		StudentID: second.ID, EnrollmentID: firstLesson.ID,
		QuestionID: firstChoiceQuestionID, SelectedOptionIDs: []int64{ownOptionID},
	}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("второй ученик отправил ответ в чужое прохождение: %v", err)
	}
	var foreignSavedAnswers, foreignAttempts int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM student_answers WHERE enrollment_id = $1 AND lesson_version_id = $2
	`, firstLesson.ID, versionIDs[0]).Scan(&foreignSavedAnswers); err != nil {
		t.Fatalf("проверить отсутствие чужого сохранённого ответа: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM answer_attempts WHERE enrollment_id = $1 AND question_id = $2
	`, firstLesson.ID, firstChoiceQuestionID).Scan(&foreignAttempts); err != nil {
		t.Fatalf("проверить отсутствие чужой попытки ответа: %v", err)
	}
	if foreignSavedAnswers != 0 || foreignAttempts != 0 {
		t.Fatalf("запрещённая отправка изменила базу: saved_answers=%d attempts=%d", foreignSavedAnswers, foreignAttempts)
	}
	if _, err := answers.GetSavedAnswer(ctx, second.ID, firstLesson.ID, firstChoiceQuestionID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("второй ученик прочитал чужой ответ: %v", err)
	}
	if _, err := answers.Submit(ctx, AnswerSubmission{
		StudentID: first.ID, EnrollmentID: firstLesson.ID,
		QuestionID: foreignQuestionID, AnswerText: "Подмена версии вопроса",
	}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("владелец прохождения ответил на вопрос из другой версии: %v", err)
	}

	// The enrollment owner cannot use a valid option from a different question.
	if _, err := answers.Submit(ctx, AnswerSubmission{
		StudentID: first.ID, EnrollmentID: firstLesson.ID,
		QuestionID: firstChoiceQuestionID, SelectedOptionIDs: []int64{foreignOptionID},
	}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("вариант из другого вопроса принят: %v", err)
	}
	if _, err := answers.Submit(ctx, AnswerSubmission{
		StudentID: first.ID, EnrollmentID: firstLesson.ID,
		QuestionID: firstChoiceQuestionID, SelectedOptionIDs: []int64{ownOptionID},
	}); err != nil {
		t.Fatalf("собственный вариант ответа должен приниматься: %v", err)
	}
	if saved, err := answers.GetSavedAnswer(ctx, first.ID, firstLesson.ID, firstChoiceQuestionID); err != nil ||
		len(saved.SelectedOptionIDs) != 1 || saved.SelectedOptionIDs[0] != ownOptionID {
		t.Fatalf("собственный ответ не прочитан после отправки: saved=%+v err=%v", saved, err)
	}
	if _, err := answers.GetSavedAnswer(ctx, second.ID, firstLesson.ID, firstChoiceQuestionID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("второй ученик прочитал ответ по ID чужого прохождения: %v", err)
	}
	if history, err := answers.ListAttemptHistory(ctx, second.ID, firstLesson.ID, firstChoiceQuestionID); err != nil || len(history) != 0 {
		t.Fatalf("второй ученик получил историю попыток чужого прохождения: history=%+v err=%v", history, err)
	}
	if saved, latest, err := answers.GetNavigationAnswerState(ctx, second.ID, firstLesson.ID, firstChoiceQuestionID); !errors.Is(err, ErrNotFound) || saved != nil || latest != nil {
		t.Fatalf("второй ученик получил состояние ответа чужого прохождения: saved=%+v latest=%+v err=%v", saved, latest, err)
	}
}
