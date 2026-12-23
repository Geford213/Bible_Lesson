package postgres

import (
	"context"
	"errors"
	"strings"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/domain"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

func (r *CatalogRepository) CreateDraftLesson(ctx context.Context, params domain.CreateLessonParams) (domain.Lesson, error) {
	params.Title = strings.TrimSpace(params.Title)
	if params.CourseID <= 0 || params.Title == "" || len(params.Title) > 200 ||
		params.CreatedByStaffID < 0 ||
		(params.Description != nil && len(*params.Description) > 4000) {
		return domain.Lesson{}, ErrInvalidInput
	}
	var description any
	if params.Description != nil && strings.TrimSpace(*params.Description) != "" {
		value := strings.TrimSpace(*params.Description)
		description = value
	}

	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return domain.Lesson{}, mapDatabaseError("начать транзакцию создания урока", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var courseTitle, courseStatus string
	if err := tx.QueryRow(ctx, `
		SELECT title, status FROM courses WHERE id = $1 FOR UPDATE
	`, params.CourseID).Scan(&courseTitle, &courseStatus); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Lesson{}, ErrNotFound
		}
		return domain.Lesson{}, mapDatabaseError("проверить курс для нового урока", err)
	}
	if courseStatus != "draft" && courseStatus != "published" {
		return domain.Lesson{}, ErrInvalidState
	}

	var position int
	if err := tx.QueryRow(ctx, `
		SELECT COALESCE(MAX(position), 0) + 1
		FROM course_lessons WHERE course_id = $1
	`, params.CourseID).Scan(&position); err != nil {
		return domain.Lesson{}, mapDatabaseError("определить позицию нового урока", err)
	}

	var lessonID, versionID int64
	if err := tx.QueryRow(ctx, "INSERT INTO lessons DEFAULT VALUES RETURNING id").Scan(&lessonID); err != nil {
		return domain.Lesson{}, mapDatabaseError("создать урок", err)
	}
	if err := tx.QueryRow(ctx, `
		INSERT INTO lesson_versions (lesson_id, version_number, title, description, status, created_by_staff_id)
		VALUES ($1, 1, $2, $3, 'draft', NULLIF($4, 0))
		RETURNING id
	`, lessonID, params.Title, description, params.CreatedByStaffID).Scan(&versionID); err != nil {
		return domain.Lesson{}, mapDatabaseError("создать черновую версию урока", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO course_lessons (course_id, lesson_id, position)
		VALUES ($1, $2, $3)
	`, params.CourseID, lessonID, position); err != nil {
		return domain.Lesson{}, mapDatabaseError("добавить урок в курс", err)
	}
	if params.CreatedByStaffID > 0 {
		if _, err := tx.Exec(ctx, `
			INSERT INTO audit_events (actor_staff_id, action, entity_type, entity_id, details)
			VALUES ($1, 'lesson.draft.create', 'lesson', $2,
			        jsonb_build_object('course_id', $3::bigint, 'version_number', 1, 'status', 'draft'))
		`, params.CreatedByStaffID, lessonID, params.CourseID); err != nil {
			return domain.Lesson{}, mapDatabaseError("записать аудит создания урока", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Lesson{}, mapDatabaseError("зафиксировать создание урока", err)
	}

	return domain.Lesson{
		ID: lessonID, CourseID: params.CourseID, CourseTitle: courseTitle,
		Position: position, LessonVersionID: versionID, VersionNumber: 1,
		Title: params.Title, Description: cleanOptionalString(params.Description),
		QuestionCount: 0,
	}, nil
}

// ImportDraftLesson creates the lesson, questions and source materials in one transaction.
func (r *CatalogRepository) ImportDraftLesson(ctx context.Context, params domain.ImportDraftLessonParams) (domain.Lesson, error) {
	params.Title = strings.TrimSpace(params.Title)
	if params.CourseID <= 0 || params.CreatedByStaffID <= 0 || params.Title == "" ||
		len(params.Title) > 200 || len(params.Questions) == 0 || len(params.Questions) > 200 ||
		(params.Description != nil && len(strings.TrimSpace(*params.Description)) > 4000) {
		return domain.Lesson{}, ErrInvalidInput
	}
	if params.Description != nil {
		value := strings.TrimSpace(*params.Description)
		if value == "" {
			params.Description = nil
		} else {
			params.Description = &value
		}
	}

	questions := make([]domain.CreateQuestionParams, len(params.Questions))
	seenNumbers := make(map[int]struct{}, len(params.Questions))
	for index, imported := range params.Questions {
		if imported.Number <= 0 {
			return domain.Lesson{}, ErrInvalidInput
		}
		if _, exists := seenNumbers[imported.Number]; exists {
			return domain.Lesson{}, ErrInvalidInput
		}
		seenNumbers[imported.Number] = struct{}{}
		question := domain.CreateQuestionParams{
			LessonVersionID: 1, QuestionNumber: imported.Number, Prompt: imported.Prompt,
			ExpectedAnswer: imported.ExpectedAnswer, AnswerType: imported.AnswerType,
			ExpectedExplanation: imported.ExpectedExplanation, Note: imported.Note,
			BiblePassages: imported.BiblePassages, CreatedByStaffID: params.CreatedByStaffID,
		}
		for optionIndex, option := range imported.Options {
			question.Options = append(question.Options, domain.QuestionOptionInput{
				Key: string(rune('A' + optionIndex)), Text: option.Text, IsCorrect: option.IsCorrect,
			})
		}
		if err := validateQuestionCreation(&question); err != nil {
			return domain.Lesson{}, err
		}
		questions[index] = question
	}

	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return domain.Lesson{}, mapDatabaseError("начать транзакцию импорта урока", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var courseTitle, courseStatus string
	if err := tx.QueryRow(ctx, `
		SELECT title, status FROM courses WHERE id = $1 FOR UPDATE
	`, params.CourseID).Scan(&courseTitle, &courseStatus); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Lesson{}, ErrNotFound
		}
		return domain.Lesson{}, mapDatabaseError("проверить курс для импорта урока", err)
	}
	if courseStatus != "draft" && courseStatus != "published" {
		return domain.Lesson{}, ErrInvalidState
	}

	var position int
	if err := tx.QueryRow(ctx, `
		SELECT COALESCE(MAX(position), 0) + 1
		FROM course_lessons WHERE course_id = $1
	`, params.CourseID).Scan(&position); err != nil {
		return domain.Lesson{}, mapDatabaseError("определить позицию импортируемого урока", err)
	}

	var lessonID, versionID int64
	if err := tx.QueryRow(ctx, "INSERT INTO lessons DEFAULT VALUES RETURNING id").Scan(&lessonID); err != nil {
		return domain.Lesson{}, mapDatabaseError("создать импортируемый урок", err)
	}
	if err := tx.QueryRow(ctx, `
		INSERT INTO lesson_versions (lesson_id, version_number, title, description, status, created_by_staff_id)
		VALUES ($1, 1, $2, $3, 'draft', $4)
		RETURNING id
	`, lessonID, params.Title, cleanOptional(params.Description), params.CreatedByStaffID).Scan(&versionID); err != nil {
		return domain.Lesson{}, mapDatabaseError("создать черновую версию импортируемого урока", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO course_lessons (course_id, lesson_id, position)
		VALUES ($1, $2, $3)
	`, params.CourseID, lessonID, position); err != nil {
		return domain.Lesson{}, mapDatabaseError("добавить импортируемый урок в курс", err)
	}

	for _, questionParams := range questions {
		var questionID int64
		if err := tx.QueryRow(ctx, `
			INSERT INTO lesson_questions (
				lesson_version_id, question_number, prompt, expected_answer,
				answer_type, expected_explanation, note
			)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
			RETURNING id
		`, versionID, questionParams.QuestionNumber, questionParams.Prompt,
			cleanAnswerText(questionParams.ExpectedAnswer), questionParams.AnswerType,
			cleanOptional(questionParams.ExpectedExplanation), cleanOptional(questionParams.Note)).
			Scan(&questionID); err != nil {
			return domain.Lesson{}, mapDatabaseError("сохранить вопрос импортируемого урока", err)
		}

		for optionIndex, option := range questionParams.Options {
			if _, err := tx.Exec(ctx, `
				INSERT INTO question_options (question_id, option_key, option_text, sort_order, is_correct)
				VALUES ($1, $2, $3, $4, $5)
			`, questionID, option.Key, option.Text, optionIndex+1, option.IsCorrect); err != nil {
				return domain.Lesson{}, mapDatabaseError("сохранить вариант импортируемого вопроса", err)
			}
		}

		for passageIndex, passage := range questionParams.BiblePassages {
			var passageID int64
			if err := tx.QueryRow(ctx, `
				INSERT INTO bible_passages (
					book_name, chapter, start_verse, end_verse, translation_name, passage_text, source_note
				)
				VALUES ($1, $2, $3, $4, $5, $6, $7)
				RETURNING id
			`, passage.BookName, passage.Chapter, passage.StartVerse, passage.EndVerse,
				cleanOptional(passage.TranslationName), cleanOptional(passage.PassageText),
				cleanOptional(passage.SourceNote)).Scan(&passageID); err != nil {
				return domain.Lesson{}, mapDatabaseError("сохранить библейский отрывок импортируемого вопроса", err)
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO question_bible_passages (question_id, passage_id, sort_order)
				VALUES ($1, $2, $3)
			`, questionID, passageID, passageIndex+1); err != nil {
				return domain.Lesson{}, mapDatabaseError("связать импортируемый вопрос с библейским отрывком", err)
			}
		}
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_events (actor_staff_id, action, entity_type, entity_id, details)
		VALUES ($1, 'lesson.docx.import', 'lesson', $2,
		        jsonb_build_object('course_id', $3::bigint, 'lesson_version_id', $4::bigint,
		                           'question_count', $5::integer, 'status', 'draft'))
	`, params.CreatedByStaffID, lessonID, params.CourseID, versionID, len(questions)); err != nil {
		return domain.Lesson{}, mapDatabaseError("записать аудит импорта урока", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Lesson{}, mapDatabaseError("зафиксировать импорт урока", err)
	}

	return domain.Lesson{
		ID: lessonID, CourseID: params.CourseID, CourseTitle: courseTitle,
		Position: position, LessonVersionID: versionID, VersionNumber: 1,
		Title: params.Title, Description: cleanOptionalString(params.Description),
		QuestionCount: len(questions),
	}, nil
}

// UpdateDraftLessonVersion changes only editable metadata on a draft version.
// The content update and its audit record commit as a single transaction.
func (r *CatalogRepository) UpdateDraftLessonVersion(ctx context.Context, versionID int64, title string, description *string, updatedByStaffID int64) error {
	title = strings.TrimSpace(title)
	if versionID <= 0 || updatedByStaffID <= 0 || title == "" || len(title) > 200 ||
		(description != nil && len(*description) > 4000) {
		return ErrInvalidInput
	}

	var descriptionValue any
	if description != nil {
		trimmed := strings.TrimSpace(*description)
		if trimmed != "" {
			descriptionValue = trimmed
		}
	}

	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return mapDatabaseError("начать изменение черновой версии урока", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var lessonID int64
	var versionNumber int
	var status string
	if err := tx.QueryRow(ctx, `
		SELECT lesson_id, version_number, status
		FROM lesson_versions
		WHERE id = $1
		FOR UPDATE
	`, versionID).Scan(&lessonID, &versionNumber, &status); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return mapDatabaseError("проверить версию урока перед изменением", err)
	}
	if status != "draft" {
		return ErrInvalidState
	}

	if _, err := tx.Exec(ctx, `
		UPDATE lesson_versions
		SET title = $1, description = $2
		WHERE id = $3 AND status = 'draft'
	`, title, descriptionValue, versionID); err != nil {
		return mapDatabaseError("обновить название и описание черновой версии урока", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE lessons SET updated_at = now() WHERE id = $1
	`, lessonID); err != nil {
		return mapDatabaseError("обновить время изменения урока", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_events (actor_staff_id, action, entity_type, entity_id, details)
		VALUES ($1, 'lesson_version.draft.update', 'lesson_version', $2,
		        jsonb_build_object('version_number', $3::integer, 'status', 'draft'))
	`, updatedByStaffID, versionID, versionNumber); err != nil {
		return mapDatabaseError("записать аудит изменения черновой версии урока", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return mapDatabaseError("зафиксировать изменение черновой версии урока", err)
	}
	return nil
}

// CreateDraftRevision создаёт новую неизменяемую версию на основе последнего опубликованного содержимого.
func (r *CatalogRepository) CreateDraftRevision(ctx context.Context, lessonID, createdByStaffID int64) (domain.Lesson, error) {
	if lessonID <= 0 || createdByStaffID < 0 {
		return domain.Lesson{}, ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return domain.Lesson{}, mapDatabaseError("начать создание версии урока", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var lockedLessonID int64
	if err := tx.QueryRow(ctx, "SELECT id FROM lessons WHERE id = $1 FOR UPDATE", lessonID).Scan(&lockedLessonID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Lesson{}, ErrNotFound
		}
		return domain.Lesson{}, mapDatabaseError("заблокировать урок для создания версии", err)
	}

	var existingDraft bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM lesson_versions WHERE lesson_id = $1 AND status = 'draft')
	`, lessonID).Scan(&existingDraft); err != nil {
		return domain.Lesson{}, mapDatabaseError("проверить существование черновой версии", err)
	}
	if existingDraft {
		return domain.Lesson{}, ErrInvalidState
	}

	var baseVersionID int64
	var baseTitle string
	var baseDescription pgtype.Text
	if err := tx.QueryRow(ctx, `
		SELECT id, title, description
		FROM lesson_versions
		WHERE lesson_id = $1 AND status IN ('published', 'archived')
		ORDER BY version_number DESC
		LIMIT 1
	`, lessonID).Scan(&baseVersionID, &baseTitle, &baseDescription); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Lesson{}, ErrInvalidState
		}
		return domain.Lesson{}, mapDatabaseError("найти исходную опубликованную версию", err)
	}

	var nextVersionNumber int
	if err := tx.QueryRow(ctx, `
		SELECT COALESCE(MAX(version_number), 0) + 1
		FROM lesson_versions WHERE lesson_id = $1
	`, lessonID).Scan(&nextVersionNumber); err != nil {
		return domain.Lesson{}, mapDatabaseError("определить номер новой версии", err)
	}

	var newVersionID int64
	var description any
	if baseDescription.Valid {
		description = baseDescription.String
	}
	if err := tx.QueryRow(ctx, `
		INSERT INTO lesson_versions (lesson_id, version_number, title, description, status, created_by_staff_id)
		VALUES ($1, $2, $3, $4, 'draft', NULLIF($5, 0))
		RETURNING id
	`, lessonID, nextVersionNumber, baseTitle, description, createdByStaffID).Scan(&newVersionID); err != nil {
		return domain.Lesson{}, mapDatabaseError("создать черновую версию урока", err)
	}

	type questionCopy struct {
		oldID           int64
		newID           int64
		number          int
		prompt          string
		expectedAnswer  string
		answerType      string
		expectedExplain pgtype.Text
	}
	rows, err := tx.Query(ctx, `
		SELECT id, question_number, prompt, expected_answer, answer_type, expected_explanation
		FROM lesson_questions
		WHERE lesson_version_id = $1
		ORDER BY question_number
	`, baseVersionID)
	if err != nil {
		return domain.Lesson{}, mapDatabaseError("получить вопросы исходной версии", err)
	}
	questions := make([]questionCopy, 0)
	for rows.Next() {
		var item questionCopy
		if err := rows.Scan(&item.oldID, &item.number, &item.prompt, &item.expectedAnswer,
			&item.answerType, &item.expectedExplain); err != nil {
			rows.Close()
			return domain.Lesson{}, mapDatabaseError("прочитать вопрос исходной версии", err)
		}
		questions = append(questions, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return domain.Lesson{}, mapDatabaseError("обойти вопросы исходной версии", err)
	}
	rows.Close()

	for index := range questions {
		item := &questions[index]
		var explanation any
		if item.expectedExplain.Valid {
			explanation = item.expectedExplain.String
		}
		if err := tx.QueryRow(ctx, `
			INSERT INTO lesson_questions (
				lesson_version_id, question_number, prompt, expected_answer, answer_type, expected_explanation
			)
			VALUES ($1, $2, $3, $4, $5, $6)
			RETURNING id
		`, newVersionID, item.number, item.prompt, item.expectedAnswer, item.answerType, explanation).Scan(&item.newID); err != nil {
			return domain.Lesson{}, mapDatabaseError("скопировать вопрос в новую версию", err)
		}
		copyStatements := []struct {
			name string
			sql  string
		}{
			{
				name: "варианты ответа",
				sql: `INSERT INTO question_options (question_id, option_key, option_text, sort_order, is_correct)
				      SELECT $1, option_key, option_text, sort_order, is_correct
				      FROM question_options WHERE question_id = $2`,
			},
			{
				name: "критерии оценки",
				sql: `INSERT INTO question_criteria (question_id, criterion_key, description, weight, is_required, sort_order)
				      SELECT $1, criterion_key, description, weight, is_required, sort_order
				      FROM question_criteria WHERE question_id = $2`,
			},
			{
				name: "распространённые ошибки",
				sql: `INSERT INTO question_common_mistakes (question_id, mistake_text, explanation, sort_order)
				      SELECT $1, mistake_text, explanation, sort_order
				      FROM question_common_mistakes WHERE question_id = $2`,
			},
			{
				name: "библейские отрывки",
				sql: `INSERT INTO question_bible_passages (question_id, passage_id, sort_order)
				      SELECT $1, passage_id, sort_order
				      FROM question_bible_passages WHERE question_id = $2`,
			},
		}
		for _, statement := range copyStatements {
			if _, err := tx.Exec(ctx, statement.sql, item.newID, item.oldID); err != nil {
				return domain.Lesson{}, mapDatabaseError("скопировать "+statement.name, err)
			}
		}
	}

	var result domain.Lesson
	var publishedCourseTitle pgtype.Text
	err = tx.QueryRow(ctx, `
		SELECT cl.course_id, c.title, cl.position
		FROM course_lessons cl
		JOIN courses c ON c.id = cl.course_id
		WHERE cl.lesson_id = $1
		ORDER BY c.id
		LIMIT 1
	`, lessonID).Scan(&result.CourseID, &publishedCourseTitle, &result.Position)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return domain.Lesson{}, mapDatabaseError("получить курс урока", err)
	}
	result.ID = lessonID
	result.LessonVersionID = newVersionID
	result.VersionNumber = nextVersionNumber
	result.Title = baseTitle
	result.Description = cleanOptionalString(func() *string {
		if baseDescription.Valid {
			value := baseDescription.String
			return &value
		}
		return nil
	}())
	result.QuestionCount = len(questions)
	if publishedCourseTitle.Valid {
		result.CourseTitle = publishedCourseTitle.String
	}
	if createdByStaffID > 0 {
		if _, err := tx.Exec(ctx, `
			INSERT INTO audit_events (actor_staff_id, action, entity_type, entity_id, details)
			VALUES ($1, 'lesson.draft_revision.create', 'lesson_version', $2,
			        jsonb_build_object('lesson_id', $3::bigint, 'base_version_id', $4::bigint,
			                           'version_number', $5::integer, 'status', 'draft'))
		`, createdByStaffID, newVersionID, lessonID, baseVersionID, nextVersionNumber); err != nil {
			return domain.Lesson{}, mapDatabaseError("записать аудит создания новой версии урока", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Lesson{}, mapDatabaseError("зафиксировать новую версию урока", err)
	}
	return result, nil
}
