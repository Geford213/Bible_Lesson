package docximport

import (
	"fmt"
	"strings"
)

func validateImportedQuestion(question *QuestionImport) error {
	question.ExpectedAnswer = strings.TrimSpace(question.ExpectedAnswer)
	question.bibleReferences = strings.TrimSpace(question.bibleReferences)
	question.scriptureText = strings.TrimSpace(question.scriptureText)
	if question.ExpectedExplanation != nil {
		value := strings.TrimSpace(*question.ExpectedExplanation)
		question.ExpectedExplanation = &value
	}
	if question.Note != nil {
		value := strings.TrimSpace(*question.Note)
		question.Note = &value
	}
	for field, value := range map[string]string{
		"Библейские ссылки":    question.bibleReferences,
		"Текст Писания":        question.scriptureText,
		"Предполагаемый ответ": question.ExpectedAnswer,
		"Объяснение":           valueOf(question.ExpectedExplanation),
		"Пометка":              valueOf(question.Note),
	} {
		if question.seenFields[field] && strings.TrimSpace(value) == "" {
			return lessonError(question.Number, fmt.Sprintf("поле «%s» пусто", field))
		}
	}
	if len(question.Options) == 0 {
		if question.choiceMarkerType != "" {
			return lessonError(question.Number, "тип вопроса не определён однозначно")
		}
		if strings.TrimSpace(question.ExpectedAnswer) == "" {
			return lessonError(question.Number, "у свободного ответа отсутствует поле «Предполагаемый ответ»")
		}
		if len(question.ExpectedAnswer) > maxQuestionTextBytes {
			return lessonError(question.Number, "предполагаемый ответ слишком длинный")
		}
		question.AnswerType = "text"
	} else {
		if strings.TrimSpace(question.ExpectedAnswer) != "" {
			return lessonError(question.Number, "нельзя одновременно указывать предполагаемый ответ и варианты выбора")
		}
		if question.choiceMarkerType == "mixed_choice" {
			return lessonError(question.Number, "смешаны маркеры единственного и множественного выбора")
		}
		correct := 0
		for _, option := range question.Options {
			if option.IsCorrect {
				correct++
			}
		}
		switch question.choiceMarkerType {
		case "single_choice":
			if correct == 0 {
				return lessonError(question.Number, "у вопроса с единственным выбором нет правильного ответа")
			}
			if correct != 1 {
				return lessonError(question.Number, "у вопроса с единственным выбором указано несколько правильных ответов")
			}
		case "multiple_choice":
			if correct == 0 {
				return lessonError(question.Number, "у вопроса с множественным выбором нет правильного ответа")
			}
			if correct < 2 {
				return lessonError(question.Number, "у вопроса с множественным выбором должно быть не менее двух правильных ответов")
			}
		default:
			return lessonError(question.Number, "у вопроса с вариантами ответа нет правильного ответа")
		}
		question.AnswerType = question.choiceMarkerType
	}

	if len(question.bibleReferences) > maxQuestionTextBytes ||
		len(question.scriptureText) > maxQuestionTextBytes ||
		len(valueOf(question.ExpectedExplanation)) > maxQuestionTextBytes ||
		len(valueOf(question.Note)) > maxQuestionTextBytes {
		return lessonError(question.Number, "текст одного из дополнительных полей слишком длинный")
	}

	if strings.TrimSpace(question.scriptureText) != "" && strings.TrimSpace(question.bibleReferences) == "" {
		return lessonError(question.Number, "текст Писания указан без библейской ссылки")
	}
	if strings.TrimSpace(question.bibleReferences) != "" {
		references := splitBibleReferences(question.bibleReferences)
		if len(references) == 0 || len(references) > maxBiblePassages {
			return lessonError(question.Number, fmt.Sprintf("количество библейских ссылок должно быть от 1 до %d", maxBiblePassages))
		}
		for _, reference := range references {
			passage, err := parseBibleReference(reference, strings.TrimSpace(question.scriptureText))
			if err != nil {
				return lessonError(question.Number, err.Error())
			}
			question.BiblePassages = append(question.BiblePassages, passage)
		}
	}
	if question.ExpectedExplanation != nil {
		value := strings.TrimSpace(*question.ExpectedExplanation)
		question.ExpectedExplanation = &value
	}
	if question.Note != nil {
		value := strings.TrimSpace(*question.Note)
		question.Note = &value
	}
	return nil
}

func valueOf(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func lessonError(questionNumber int, problem string) error {
	if questionNumber > 0 {
		return fmt.Errorf("%w: вопрос %d: %s", ErrInvalidLessonStructure, questionNumber, problem)
	}
	return fmt.Errorf("%w: %s", ErrInvalidLessonStructure, problem)
}
