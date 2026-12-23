package postgres

import (
	"context"
	"errors"
	"math"
	"strings"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/domain"
	"github.com/jackc/pgx/v5"
)

func (r *CatalogRepository) ListQuestionsForStaffVersion(ctx context.Context, lessonVersionID int64) ([]domain.LessonQuestion, error) {
	if lessonVersionID <= 0 {
		return nil, ErrInvalidInput
	}
	return NewContentRepository(r.pool).ListQuestionsForStaffVersion(ctx, lessonVersionID)
}

func (r *CatalogRepository) CreateQuestionWithMaterials(ctx context.Context, params domain.CreateQuestionParams) (domain.LessonQuestion, error) {
	if params.CreatedByStaffID < 0 || len(params.Prompt) > 4000 || len(params.ExpectedAnswer) > 4000 ||
		len(params.Options) > 20 || len(params.Criteria) > 50 ||
		len(params.CommonMistakes) > 50 || len(params.BiblePassages) > 20 ||
		(params.ExpectedExplanation != nil && len(strings.TrimSpace(*params.ExpectedExplanation)) > 4000) ||
		(params.Note != nil && len(strings.TrimSpace(*params.Note)) > 4000) {
		return domain.LessonQuestion{}, ErrInvalidInput
	}
	if err := validateQuestionCreation(&params); err != nil {
		return domain.LessonQuestion{}, err
	}

	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return domain.LessonQuestion{}, mapDatabaseError("начать транзакцию создания вопроса", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var versionStatus string
	if err := tx.QueryRow(ctx, `
		SELECT status FROM lesson_versions WHERE id = $1 FOR UPDATE
	`, params.LessonVersionID).Scan(&versionStatus); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.LessonQuestion{}, ErrNotFound
		}
		return domain.LessonQuestion{}, mapDatabaseError("проверить версию для нового вопроса", err)
	}
	if versionStatus != "draft" {
		return domain.LessonQuestion{}, ErrInvalidState
	}

	var question domain.LessonQuestion
	if err := tx.QueryRow(ctx, `
		INSERT INTO lesson_questions (
			lesson_version_id, question_number, prompt, expected_answer,
			answer_type, expected_explanation, note
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id, created_at, updated_at
	`, params.LessonVersionID, params.QuestionNumber, strings.TrimSpace(params.Prompt),
		cleanAnswerText(params.ExpectedAnswer), params.AnswerType, cleanOptional(params.ExpectedExplanation),
		cleanOptional(params.Note),
	).Scan(&question.ID, &question.CreatedAt, &question.UpdatedAt); err != nil {
		return domain.LessonQuestion{}, mapDatabaseError("создать вопрос урока", err)
	}
	question.LessonVersionID = params.LessonVersionID
	question.QuestionNumber = params.QuestionNumber
	question.Prompt = strings.TrimSpace(params.Prompt)
	question.ExpectedAnswer = strings.TrimSpace(params.ExpectedAnswer)
	question.AnswerType = params.AnswerType
	question.ExpectedExplanation = cleanOptionalString(params.ExpectedExplanation)
	question.Note = cleanOptionalString(params.Note)

	batch := &pgx.Batch{}
	batchCount := len(params.Options) + len(params.Criteria) + len(params.CommonMistakes)
	for index, option := range params.Options {
		batch.Queue(`
			INSERT INTO question_options (question_id, option_key, option_text, sort_order, is_correct)
			VALUES ($1, $2, $3, $4, $5)
			RETURNING id
		`, question.ID, strings.TrimSpace(option.Key), strings.TrimSpace(option.Text), index+1, option.IsCorrect)
	}
	for index, criterion := range params.Criteria {
		weight := criterion.Weight
		if weight == 0 {
			weight = 1
		}
		required := true
		if criterion.Required != nil {
			required = *criterion.Required
		}
		batch.Queue(`
			INSERT INTO question_criteria (question_id, criterion_key, description, weight, is_required, sort_order)
			VALUES ($1, $2, $3, $4, $5, $6)
		`, question.ID, strings.TrimSpace(criterion.Key), strings.TrimSpace(criterion.Description), weight, required, index+1)
	}
	for index, mistake := range params.CommonMistakes {
		batch.Queue(`
			INSERT INTO question_common_mistakes (question_id, mistake_text, explanation, sort_order)
			VALUES ($1, $2, $3, $4)
		`, question.ID, strings.TrimSpace(mistake.Text), strings.TrimSpace(mistake.Explanation), index+1)
	}
	if batchCount > 0 {
		results := tx.SendBatch(ctx, batch)
		for index := range params.Options {
			var optionID int64
			if err := results.QueryRow().Scan(&optionID); err != nil {
				_ = results.Close()
				return domain.LessonQuestion{}, mapDatabaseError("создать вариант ответа", err)
			}
			question.Options = append(question.Options, domain.QuestionOption{
				ID: optionID, Key: strings.TrimSpace(params.Options[index].Key),
				Text: strings.TrimSpace(params.Options[index].Text), IsCorrect: params.Options[index].IsCorrect,
			})
		}
		for range params.Criteria {
			if _, err := results.Exec(); err != nil {
				_ = results.Close()
				return domain.LessonQuestion{}, mapDatabaseError("создать критерий оценки", err)
			}
		}
		for range params.CommonMistakes {
			if _, err := results.Exec(); err != nil {
				_ = results.Close()
				return domain.LessonQuestion{}, mapDatabaseError("создать пояснение типичной ошибки", err)
			}
		}
		if err := results.Close(); err != nil {
			return domain.LessonQuestion{}, mapDatabaseError("завершить пакет создания материалов вопроса", err)
		}
	}
	question.Criteria = make([]domain.QuestionCriterion, 0, len(params.Criteria))
	for _, criterion := range params.Criteria {
		weight := criterion.Weight
		if weight == 0 {
			weight = 1
		}
		required := true
		if criterion.Required != nil {
			required = *criterion.Required
		}
		question.Criteria = append(question.Criteria, domain.QuestionCriterion{
			Key: strings.TrimSpace(criterion.Key), Description: strings.TrimSpace(criterion.Description),
			Weight: weight, Required: required,
		})
	}
	question.CommonMistakes = params.CommonMistakes
	question.BiblePassages = make([]domain.BiblePassage, 0, len(params.BiblePassages))
	for index, passage := range params.BiblePassages {
		var passageID int64
		var translationName, passageText, sourceNote any
		if value := cleanOptional(passage.TranslationName); value != nil {
			translationName = value
		}
		if value := cleanOptional(passage.PassageText); value != nil {
			passageText = value
		}
		if value := cleanOptional(passage.SourceNote); value != nil {
			sourceNote = value
		}
		if err := tx.QueryRow(ctx, `
			INSERT INTO bible_passages (
				book_name, chapter, start_verse, end_verse,
				translation_name, passage_text, source_note
			)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
			RETURNING id
		`, strings.TrimSpace(passage.BookName), passage.Chapter, passage.StartVerse,
			passage.EndVerse, translationName, passageText, sourceNote).Scan(&passageID); err != nil {
			return domain.LessonQuestion{}, mapDatabaseError("создать библейский отрывок", err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO question_bible_passages (question_id, passage_id, sort_order)
			VALUES ($1, $2, $3)
		`, question.ID, passageID, index+1); err != nil {
			return domain.LessonQuestion{}, mapDatabaseError("связать вопрос с библейским отрывком", err)
		}
		question.BiblePassages = append(question.BiblePassages, domain.BiblePassage{
			ID: passageID, BookName: strings.TrimSpace(passage.BookName),
			Chapter: passage.Chapter, StartVerse: passage.StartVerse, EndVerse: passage.EndVerse,
			TranslationName: cleanOptionalString(passage.TranslationName),
			PassageText:     cleanOptionalString(passage.PassageText),
			SourceNote:      cleanOptionalString(passage.SourceNote),
		})
	}

	if params.CreatedByStaffID > 0 {
		if _, err := tx.Exec(ctx, `
			INSERT INTO audit_events (actor_staff_id, action, entity_type, entity_id, details)
			VALUES ($1, 'question.draft.create', 'question', $2,
			        jsonb_build_object('lesson_version_id', $3::bigint,
			                           'question_number', $4::integer,
			                           'answer_type', $5::text))
		`, params.CreatedByStaffID, question.ID, params.LessonVersionID, params.QuestionNumber, params.AnswerType); err != nil {
			return domain.LessonQuestion{}, mapDatabaseError("записать аудит создания вопроса", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.LessonQuestion{}, mapDatabaseError("зафиксировать создание вопроса и материалов", err)
	}
	return question, nil
}

func (r *CatalogRepository) UpdateQuestionWithMaterials(ctx context.Context, questionID int64, params domain.CreateQuestionParams, updatedByStaffID int64) (domain.LessonQuestion, error) {
	if questionID <= 0 || params.LessonVersionID <= 0 || updatedByStaffID <= 0 ||
		len(params.Prompt) > 4000 || len(params.ExpectedAnswer) > 4000 ||
		len(params.Options) > 20 || len(params.Criteria) > 50 ||
		len(params.CommonMistakes) > 50 || len(params.BiblePassages) > 20 ||
		(params.ExpectedExplanation != nil && len(strings.TrimSpace(*params.ExpectedExplanation)) > 4000) ||
		(params.Note != nil && len(strings.TrimSpace(*params.Note)) > 4000) {
		return domain.LessonQuestion{}, ErrInvalidInput
	}
	if err := validateQuestionCreation(&params); err != nil {
		return domain.LessonQuestion{}, err
	}

	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return domain.LessonQuestion{}, mapDatabaseError("начать изменение вопроса", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var versionStatus string
	var question domain.LessonQuestion
	if err := tx.QueryRow(ctx, `
		SELECT lv.status, q.created_at
		FROM lesson_questions q
		JOIN lesson_versions lv ON lv.id = q.lesson_version_id
		WHERE q.id = $1 AND q.lesson_version_id = $2
		FOR UPDATE OF q, lv
	`, questionID, params.LessonVersionID).Scan(&versionStatus, &question.CreatedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.LessonQuestion{}, ErrNotFound
		}
		return domain.LessonQuestion{}, mapDatabaseError("проверить вопрос для изменения", err)
	}
	if versionStatus != "draft" {
		return domain.LessonQuestion{}, ErrInvalidState
	}

	var hasAnswers bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM student_answers WHERE question_id = $1)", questionID).Scan(&hasAnswers); err != nil {
		return domain.LessonQuestion{}, mapDatabaseError("проверить ответы перед изменением вопроса", err)
	}
	if hasAnswers {
		return domain.LessonQuestion{}, ErrInvalidState
	}

	if err := tx.QueryRow(ctx, `
		UPDATE lesson_questions
		SET question_number = $1, prompt = $2, expected_answer = $3,
		    answer_type = $4, expected_explanation = $5, note = $6, updated_at = now()
		WHERE id = $7 AND lesson_version_id = $8
		RETURNING updated_at
	`, params.QuestionNumber, params.Prompt, cleanAnswerText(params.ExpectedAnswer), params.AnswerType,
		cleanOptional(params.ExpectedExplanation), cleanOptional(params.Note), questionID, params.LessonVersionID).Scan(&question.UpdatedAt); err != nil {
		return domain.LessonQuestion{}, mapDatabaseError("обновить основной текст вопроса", err)
	}

	for _, statement := range []struct {
		name  string
		query string
	}{
		{name: "варианты ответа", query: "DELETE FROM question_options WHERE question_id = $1"},
		{name: "критерии оценки", query: "DELETE FROM question_criteria WHERE question_id = $1"},
		{name: "типичные ошибки", query: "DELETE FROM question_common_mistakes WHERE question_id = $1"},
	} {
		if _, err := tx.Exec(ctx, statement.query, questionID); err != nil {
			return domain.LessonQuestion{}, mapDatabaseError("заменить "+statement.name+" вопроса", err)
		}
	}

	passageIDs := make([]int64, 0)
	passageRows, err := tx.Query(ctx, "DELETE FROM question_bible_passages WHERE question_id = $1 RETURNING passage_id", questionID)
	if err != nil {
		return domain.LessonQuestion{}, mapDatabaseError("удалить прежние связи библейских отрывков", err)
	}
	for passageRows.Next() {
		var passageID int64
		if err := passageRows.Scan(&passageID); err != nil {
			passageRows.Close()
			return domain.LessonQuestion{}, mapDatabaseError("прочитать удалённую связь библейского отрывка", err)
		}
		passageIDs = append(passageIDs, passageID)
	}
	if err := passageRows.Err(); err != nil {
		passageRows.Close()
		return domain.LessonQuestion{}, mapDatabaseError("обойти удалённые связи библейских отрывков", err)
	}
	passageRows.Close()
	if len(passageIDs) > 0 {
		if _, err := tx.Exec(ctx, `
			DELETE FROM bible_passages p
			WHERE p.id = ANY($1::bigint[])
			  AND NOT EXISTS (
			      SELECT 1 FROM question_bible_passages link WHERE link.passage_id = p.id
			  )
		`, passageIDs); err != nil {
			return domain.LessonQuestion{}, mapDatabaseError("удалить неиспользуемые библейские отрывки", err)
		}
	}

	question.ID = questionID
	question.LessonVersionID = params.LessonVersionID
	question.QuestionNumber = params.QuestionNumber
	question.Prompt = params.Prompt
	question.ExpectedAnswer = params.ExpectedAnswer
	question.AnswerType = params.AnswerType
	question.ExpectedExplanation = cleanOptionalString(params.ExpectedExplanation)
	question.Note = cleanOptionalString(params.Note)
	question.Options = make([]domain.QuestionOption, 0, len(params.Options))
	for index, option := range params.Options {
		var optionID int64
		if err := tx.QueryRow(ctx, `
			INSERT INTO question_options (question_id, option_key, option_text, sort_order, is_correct)
			VALUES ($1, $2, $3, $4, $5)
			RETURNING id
		`, questionID, option.Key, option.Text, index+1, option.IsCorrect).Scan(&optionID); err != nil {
			return domain.LessonQuestion{}, mapDatabaseError("создать обновлённый вариант ответа", err)
		}
		question.Options = append(question.Options, domain.QuestionOption{
			ID: optionID, Key: option.Key, Text: option.Text, IsCorrect: option.IsCorrect,
		})
	}

	question.Criteria = make([]domain.QuestionCriterion, 0, len(params.Criteria))
	for index, criterion := range params.Criteria {
		weight := criterion.Weight
		if weight == 0 {
			weight = 1
		}
		required := true
		if criterion.Required != nil {
			required = *criterion.Required
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO question_criteria (question_id, criterion_key, description, weight, is_required, sort_order)
			VALUES ($1, $2, $3, $4, $5, $6)
		`, questionID, criterion.Key, criterion.Description, weight, required, index+1); err != nil {
			return domain.LessonQuestion{}, mapDatabaseError("создать обновлённый критерий оценки", err)
		}
		question.Criteria = append(question.Criteria, domain.QuestionCriterion{
			Key: criterion.Key, Description: criterion.Description, Weight: weight, Required: required,
		})
	}

	question.CommonMistakes = make([]domain.CommonMistake, 0, len(params.CommonMistakes))
	for index, mistake := range params.CommonMistakes {
		if _, err := tx.Exec(ctx, `
			INSERT INTO question_common_mistakes (question_id, mistake_text, explanation, sort_order)
			VALUES ($1, $2, $3, $4)
		`, questionID, mistake.Text, mistake.Explanation, index+1); err != nil {
			return domain.LessonQuestion{}, mapDatabaseError("создать обновлённую типичную ошибку", err)
		}
		question.CommonMistakes = append(question.CommonMistakes, mistake)
	}

	question.BiblePassages = make([]domain.BiblePassage, 0, len(params.BiblePassages))
	for index, passage := range params.BiblePassages {
		var passageID int64
		if err := tx.QueryRow(ctx, `
			INSERT INTO bible_passages (
				book_name, chapter, start_verse, end_verse,
				translation_name, passage_text, source_note
			)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
			RETURNING id
		`, passage.BookName, passage.Chapter, passage.StartVerse, passage.EndVerse,
			cleanOptional(passage.TranslationName), cleanOptional(passage.PassageText),
			cleanOptional(passage.SourceNote)).Scan(&passageID); err != nil {
			return domain.LessonQuestion{}, mapDatabaseError("создать обновлённый библейский отрывок", err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO question_bible_passages (question_id, passage_id, sort_order)
			VALUES ($1, $2, $3)
		`, questionID, passageID, index+1); err != nil {
			return domain.LessonQuestion{}, mapDatabaseError("связать обновлённый библейский отрывок с вопросом", err)
		}
		question.BiblePassages = append(question.BiblePassages, domain.BiblePassage{
			ID: passageID, BookName: passage.BookName, Chapter: passage.Chapter,
			StartVerse: passage.StartVerse, EndVerse: passage.EndVerse,
			TranslationName: cleanOptionalString(passage.TranslationName),
			PassageText:     cleanOptionalString(passage.PassageText),
			SourceNote:      cleanOptionalString(passage.SourceNote),
		})
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_events (actor_staff_id, action, entity_type, entity_id, details)
		VALUES ($1, 'question.draft.update', 'question', $2,
		        jsonb_build_object('lesson_version_id', $3::bigint,
		                           'question_number', $4::integer,
		                           'answer_type', $5::text))
	`, updatedByStaffID, questionID, params.LessonVersionID, params.QuestionNumber, params.AnswerType); err != nil {
		return domain.LessonQuestion{}, mapDatabaseError("записать аудит изменения вопроса", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.LessonQuestion{}, mapDatabaseError("зафиксировать изменение вопроса и материалов", err)
	}
	return question, nil
}

func validateQuestionCreation(params *domain.CreateQuestionParams) error {
	if params.LessonVersionID <= 0 || params.QuestionNumber <= 0 ||
		strings.TrimSpace(params.Prompt) == "" || len(strings.TrimSpace(params.ExpectedAnswer)) > 4000 ||
		(params.ExpectedExplanation != nil && len(strings.TrimSpace(*params.ExpectedExplanation)) > 4000) ||
		(params.Note != nil && len(strings.TrimSpace(*params.Note)) > 4000) {
		return ErrInvalidInput
	}
	params.Prompt = strings.TrimSpace(params.Prompt)
	params.ExpectedAnswer = strings.TrimSpace(params.ExpectedAnswer)
	params.AnswerType = strings.TrimSpace(params.AnswerType)
	switch params.AnswerType {
	case "text":
		if strings.TrimSpace(params.ExpectedAnswer) == "" || len(params.Options) != 0 {
			return ErrInvalidInput
		}
	case "single_choice", "multiple_choice":
		if len(params.Options) < 2 {
			return ErrInvalidInput
		}
	default:
		return ErrInvalidInput
	}

	optionKeys := make(map[string]struct{}, len(params.Options))
	correctOptions := 0
	for index := range params.Options {
		params.Options[index].Key = strings.TrimSpace(params.Options[index].Key)
		params.Options[index].Text = strings.TrimSpace(params.Options[index].Text)
		if params.Options[index].Key == "" || len(params.Options[index].Key) > 50 ||
			params.Options[index].Text == "" || len(params.Options[index].Text) > 1000 {
			return ErrInvalidInput
		}
		if _, exists := optionKeys[params.Options[index].Key]; exists {
			return ErrInvalidInput
		}
		optionKeys[params.Options[index].Key] = struct{}{}
		if params.Options[index].IsCorrect {
			correctOptions++
		}
	}
	if params.AnswerType == "single_choice" && correctOptions != 1 {
		return ErrInvalidInput
	}
	if params.AnswerType == "multiple_choice" && correctOptions == 0 {
		return ErrInvalidInput
	}

	criterionKeys := make(map[string]struct{}, len(params.Criteria))
	for index := range params.Criteria {
		params.Criteria[index].Key = strings.TrimSpace(params.Criteria[index].Key)
		params.Criteria[index].Description = strings.TrimSpace(params.Criteria[index].Description)
		weight := params.Criteria[index].Weight
		if weight == 0 {
			weight = 1
			params.Criteria[index].Weight = weight
		}
		if params.Criteria[index].Key == "" || len(params.Criteria[index].Key) > 100 ||
			params.Criteria[index].Description == "" || len(params.Criteria[index].Description) > 2000 ||
			weight < 0 || math.IsNaN(weight) || math.IsInf(weight, 0) {
			return ErrInvalidInput
		}
		if _, exists := criterionKeys[params.Criteria[index].Key]; exists {
			return ErrInvalidInput
		}
		criterionKeys[params.Criteria[index].Key] = struct{}{}
	}
	for index := range params.CommonMistakes {
		params.CommonMistakes[index].Text = strings.TrimSpace(params.CommonMistakes[index].Text)
		params.CommonMistakes[index].Explanation = strings.TrimSpace(params.CommonMistakes[index].Explanation)
		if params.CommonMistakes[index].Text == "" || len(params.CommonMistakes[index].Text) > 2000 ||
			params.CommonMistakes[index].Explanation == "" || len(params.CommonMistakes[index].Explanation) > 4000 {
			return ErrInvalidInput
		}
	}
	for index := range params.BiblePassages {
		passage := &params.BiblePassages[index]
		passage.BookName = strings.TrimSpace(passage.BookName)
		if passage.BookName == "" || len(passage.BookName) > 100 || passage.Chapter <= 0 ||
			passage.StartVerse <= 0 || passage.EndVerse < passage.StartVerse ||
			(passage.TranslationName != nil && len(strings.TrimSpace(*passage.TranslationName)) > 100) ||
			(passage.PassageText != nil && len(strings.TrimSpace(*passage.PassageText)) > 4000) ||
			(passage.SourceNote != nil && len(strings.TrimSpace(*passage.SourceNote)) > 1000) {
			return ErrInvalidInput
		}
	}
	return nil
}

func cleanAnswerText(value string) any {
	cleaned := strings.TrimSpace(value)
	if cleaned == "" {
		return nil
	}
	return cleaned
}

func cleanOptional(value *string) any {
	if value == nil {
		return nil
	}
	cleaned := strings.TrimSpace(*value)
	if cleaned == "" {
		return nil
	}
	return cleaned
}

func cleanOptionalString(value *string) *string {
	if cleaned, ok := cleanOptional(value).(string); ok {
		return &cleaned
	}
	return nil
}
