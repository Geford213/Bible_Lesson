package domain

import (
	"fmt"
	"math"
	"strings"
)

const (
	MaxCategoryTitleBytes        = 120
	MaxCourseSlugBytes           = 100
	MaxCourseTitleBytes          = 200
	MaxCourseDescriptionBytes    = 4000
	MaxLessonTitleBytes          = 200
	MaxLessonDescriptionBytes    = 4000
	MaxQuestionPromptBytes       = 4000
	MaxQuestionAnswerBytes       = 4000
	MaxQuestionOptions           = 20
	MinChoiceQuestionOptions     = 2
	MaxOptionKeyBytes            = 50
	MaxOptionTextBytes           = 1000
	MaxQuestionCriteria          = 50
	MaxCriterionKeyBytes         = 100
	MaxCriterionDescriptionBytes = 2000
	MaxCommonMistakes            = 50
	MaxMistakeTextBytes          = 2000
	MaxMistakeExplanationBytes   = 4000
	MaxBiblePassagesPerQuestion  = 20
	MaxBibleBookNameBytes        = 100
	MaxTranslationNameBytes      = 100
	MaxPassageTextBytes          = 4000
	MaxPassageSourceNoteBytes    = 1000
	MaxQuestionsPerLesson        = 200
)

// ValidateCategoryTitle validates the current flat category title constraint.
func ValidateCategoryTitle(title string) error {
	title = strings.TrimSpace(title)
	if title == "" || len(title) > MaxCategoryTitleBytes {
		return fmt.Errorf("%w: category title must contain 1..%d bytes", ErrInvalidContent, MaxCategoryTitleBytes)
	}
	return nil
}

// ValidateCourseSlug enforces the slug format currently accepted by the
// PostgreSQL authoring adapter: lowercase ASCII letters, digits and single
// hyphens, with no leading or trailing hyphen.
func ValidateCourseSlug(slug string) error {
	if slug == "" || len(slug) > MaxCourseSlugBytes || strings.HasPrefix(slug, "-") || strings.HasSuffix(slug, "-") {
		return fmt.Errorf("%w: invalid course slug", ErrInvalidContent)
	}
	previousHyphen := false
	for _, char := range slug {
		isLetter := char >= 'a' && char <= 'z'
		isDigit := char >= '0' && char <= '9'
		if char == '-' {
			if previousHyphen {
				return fmt.Errorf("%w: invalid course slug", ErrInvalidContent)
			}
			previousHyphen = true
			continue
		}
		if !isLetter && !isDigit {
			return fmt.Errorf("%w: invalid course slug", ErrInvalidContent)
		}
		previousHyphen = false
	}
	return nil
}

// Validate checks the input constraints applied when creating a draft course.
// An empty slug is allowed because the persistence adapter generates it.
func (p CreateCourseParams) Validate() error {
	title := strings.TrimSpace(p.Title)
	if title == "" || len(title) > MaxCourseTitleBytes ||
		p.CreatedByStaffID < 0 ||
		(p.Description != nil && len(*p.Description) > MaxCourseDescriptionBytes) {
		return fmt.Errorf("%w: invalid draft course data", ErrInvalidContent)
	}
	if strings.TrimSpace(p.Slug) != "" {
		if err := ValidateCourseSlug(strings.TrimSpace(p.Slug)); err != nil {
			return err
		}
	}
	return nil
}

// Validate checks the input constraints applied when creating a lesson.
func (p CreateLessonParams) Validate() error {
	if p.CourseID <= 0 || strings.TrimSpace(p.Title) == "" ||
		len(strings.TrimSpace(p.Title)) > MaxLessonTitleBytes ||
		p.CreatedByStaffID < 0 ||
		(p.Description != nil && len(*p.Description) > MaxLessonDescriptionBytes) {
		return fmt.Errorf("%w: invalid draft lesson data", ErrInvalidContent)
	}
	return nil
}

// Validate checks the repository-level validation rules for a manually
// authored question. Optional values are not normalized here; normalization
// remains the responsibility of the application workflow.
func (p CreateQuestionParams) Validate() error {
	if p.LessonVersionID <= 0 || p.QuestionNumber <= 0 ||
		strings.TrimSpace(p.Prompt) == "" || len(strings.TrimSpace(p.Prompt)) > MaxQuestionPromptBytes ||
		len(strings.TrimSpace(p.ExpectedAnswer)) > MaxQuestionAnswerBytes ||
		p.CreatedByStaffID < 0 ||
		(p.ExpectedExplanation != nil && len(strings.TrimSpace(*p.ExpectedExplanation)) > MaxQuestionAnswerBytes) ||
		(p.Note != nil && len(strings.TrimSpace(*p.Note)) > MaxQuestionAnswerBytes) {
		return fmt.Errorf("%w: invalid question data", ErrInvalidContent)
	}
	if err := validateAnswerAndOptions(p.AnswerType, p.ExpectedAnswer, p.Options); err != nil {
		return err
	}
	if len(p.Criteria) > MaxQuestionCriteria {
		return fmt.Errorf("%w: too many question criteria", ErrInvalidContent)
	}
	criterionKeys := make(map[string]struct{}, len(p.Criteria))
	for _, criterion := range p.Criteria {
		key := strings.TrimSpace(criterion.Key)
		description := strings.TrimSpace(criterion.Description)
		if key == "" || len(key) > MaxCriterionKeyBytes ||
			description == "" || len(description) > MaxCriterionDescriptionBytes ||
			criterion.Weight < 0 || math.IsNaN(criterion.Weight) || math.IsInf(criterion.Weight, 0) {
			return fmt.Errorf("%w: invalid question criterion", ErrInvalidContent)
		}
		if _, exists := criterionKeys[key]; exists {
			return fmt.Errorf("%w: duplicate question criterion key", ErrInvalidContent)
		}
		criterionKeys[key] = struct{}{}
	}
	if len(p.CommonMistakes) > MaxCommonMistakes {
		return fmt.Errorf("%w: too many common mistakes", ErrInvalidContent)
	}
	for _, mistake := range p.CommonMistakes {
		if strings.TrimSpace(mistake.Text) == "" || len(strings.TrimSpace(mistake.Text)) > MaxMistakeTextBytes ||
			strings.TrimSpace(mistake.Explanation) == "" || len(strings.TrimSpace(mistake.Explanation)) > MaxMistakeExplanationBytes {
			return fmt.Errorf("%w: invalid common mistake", ErrInvalidContent)
		}
	}
	if err := validateBiblePassages(p.BiblePassages); err != nil {
		return err
	}
	return nil
}

// Validate checks an imported lesson before it is sent to the atomic draft
// persistence operation. It intentionally retains the current import rules.
func (p ImportDraftLessonParams) Validate() error {
	if p.CourseID <= 0 || p.CreatedByStaffID <= 0 ||
		strings.TrimSpace(p.Title) == "" || len(strings.TrimSpace(p.Title)) > MaxLessonTitleBytes ||
		len(p.Questions) == 0 || len(p.Questions) > MaxQuestionsPerLesson ||
		(p.Description != nil && len(strings.TrimSpace(*p.Description)) > MaxLessonDescriptionBytes) {
		return fmt.Errorf("%w: invalid imported lesson data", ErrInvalidContent)
	}
	seenNumbers := make(map[int]struct{}, len(p.Questions))
	for _, question := range p.Questions {
		if err := question.Validate(); err != nil {
			return err
		}
		if _, exists := seenNumbers[question.Number]; exists {
			return fmt.Errorf("%w: duplicate question number", ErrInvalidContent)
		}
		seenNumbers[question.Number] = struct{}{}
	}
	return nil
}

// Validate checks one imported question using the current authoring-service
// import policy. The DOCX adapter may apply additional format-specific checks.
func (p ImportDraftQuestionParams) Validate() error {
	if p.Number <= 0 || strings.TrimSpace(p.Prompt) == "" ||
		len(strings.TrimSpace(p.Prompt)) > MaxQuestionPromptBytes {
		return fmt.Errorf("%w: invalid imported question", ErrInvalidContent)
	}
	if p.ExpectedExplanation != nil &&
		(strings.TrimSpace(*p.ExpectedExplanation) == "" || len(strings.TrimSpace(*p.ExpectedExplanation)) > MaxQuestionAnswerBytes) {
		return fmt.Errorf("%w: invalid imported question explanation", ErrInvalidContent)
	}
	if p.Note != nil &&
		(strings.TrimSpace(*p.Note) == "" || len(strings.TrimSpace(*p.Note)) > MaxQuestionAnswerBytes) {
		return fmt.Errorf("%w: invalid imported question note", ErrInvalidContent)
	}

	switch p.AnswerType {
	case AnswerTypeText:
		if strings.TrimSpace(p.ExpectedAnswer) == "" || len(strings.TrimSpace(p.ExpectedAnswer)) > MaxQuestionAnswerBytes ||
			len(p.Options) != 0 {
			return fmt.Errorf("%w: invalid imported text question", ErrInvalidContent)
		}
	case AnswerTypeSingleChoice, AnswerTypeMultipleChoice:
		if strings.TrimSpace(p.ExpectedAnswer) != "" ||
			len(p.Options) < MinChoiceQuestionOptions || len(p.Options) > MaxQuestionOptions {
			return fmt.Errorf("%w: invalid imported choice question", ErrInvalidContent)
		}
		correct := 0
		for _, option := range p.Options {
			if strings.TrimSpace(option.Text) == "" || len(strings.TrimSpace(option.Text)) > MaxOptionTextBytes {
				return fmt.Errorf("%w: invalid imported answer option", ErrInvalidContent)
			}
			if option.IsCorrect {
				correct++
			}
		}
		if (p.AnswerType == AnswerTypeSingleChoice && correct != 1) ||
			(p.AnswerType == AnswerTypeMultipleChoice && correct == 0) {
			return fmt.Errorf("%w: invalid number of correct imported options", ErrInvalidContent)
		}
	default:
		return fmt.Errorf("%w: unsupported answer type", ErrInvalidContent)
	}
	return validateBiblePassages(p.BiblePassages)
}

// Validate checks the validated, in-memory representation returned by a
// document parser before course and actor identity are attached.
func (p ImportedLessonContent) Validate() error {
	if strings.TrimSpace(p.Title) == "" || len(strings.TrimSpace(p.Title)) > MaxLessonTitleBytes ||
		len(p.Questions) == 0 || len(p.Questions) > MaxQuestionsPerLesson ||
		(p.Description != nil && len(strings.TrimSpace(*p.Description)) > MaxLessonDescriptionBytes) {
		return fmt.Errorf("%w: invalid imported document content", ErrInvalidContent)
	}
	seenNumbers := make(map[int]struct{}, len(p.Questions))
	for _, question := range p.Questions {
		if err := question.Validate(); err != nil {
			return err
		}
		if _, exists := seenNumbers[question.Number]; exists {
			return fmt.Errorf("%w: duplicate question number", ErrInvalidContent)
		}
		seenNumbers[question.Number] = struct{}{}
	}
	return nil
}

func validateAnswerAndOptions(answerType, expectedAnswer string, options []QuestionOptionInput) error {
	switch answerType {
	case AnswerTypeText:
		if strings.TrimSpace(expectedAnswer) == "" || len(options) != 0 {
			return fmt.Errorf("%w: invalid text question", ErrInvalidContent)
		}
	case AnswerTypeSingleChoice, AnswerTypeMultipleChoice:
		if len(options) < MinChoiceQuestionOptions || len(options) > MaxQuestionOptions {
			return fmt.Errorf("%w: invalid number of answer options", ErrInvalidContent)
		}
	default:
		return fmt.Errorf("%w: unsupported answer type", ErrInvalidContent)
	}

	keys := make(map[string]struct{}, len(options))
	correct := 0
	for _, option := range options {
		key := strings.TrimSpace(option.Key)
		text := strings.TrimSpace(option.Text)
		if key == "" || len(key) > MaxOptionKeyBytes || text == "" || len(text) > MaxOptionTextBytes {
			return fmt.Errorf("%w: invalid answer option", ErrInvalidContent)
		}
		if _, exists := keys[key]; exists {
			return fmt.Errorf("%w: duplicate answer option key", ErrInvalidContent)
		}
		keys[key] = struct{}{}
		if option.IsCorrect {
			correct++
		}
	}
	if (answerType == AnswerTypeSingleChoice && correct != 1) ||
		(answerType == AnswerTypeMultipleChoice && correct == 0) {
		return fmt.Errorf("%w: invalid number of correct answer options", ErrInvalidContent)
	}
	return nil
}

func validateBiblePassages(passages []BiblePassageInput) error {
	if len(passages) > MaxBiblePassagesPerQuestion {
		return fmt.Errorf("%w: too many Bible passages", ErrInvalidContent)
	}
	for _, passage := range passages {
		if strings.TrimSpace(passage.BookName) == "" || len(strings.TrimSpace(passage.BookName)) > MaxBibleBookNameBytes ||
			passage.Chapter <= 0 || passage.StartVerse <= 0 || passage.EndVerse < passage.StartVerse ||
			(passage.TranslationName != nil && len(strings.TrimSpace(*passage.TranslationName)) > MaxTranslationNameBytes) ||
			(passage.PassageText != nil && len(strings.TrimSpace(*passage.PassageText)) > MaxPassageTextBytes) ||
			(passage.SourceNote != nil && len(strings.TrimSpace(*passage.SourceNote)) > MaxPassageSourceNoteBytes) {
			return fmt.Errorf("%w: invalid Bible passage", ErrInvalidContent)
		}
	}
	return nil
}
