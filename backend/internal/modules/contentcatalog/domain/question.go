package domain

import "time"

// Answer types are persisted as these stable string values.
const (
	AnswerTypeText           = "text"
	AnswerTypeSingleChoice   = "single_choice"
	AnswerTypeMultipleChoice = "multiple_choice"
)

// QuestionCriterion is an internal grading criterion and is not part of the
// learner-facing question representation.
type QuestionCriterion struct {
	Key         string  `json:"key"`
	Description string  `json:"description"`
	Weight      float64 `json:"weight"`
	Required    bool    `json:"required"`
}

// QuestionOption is shared by authoring and learner projections. Correctness
// is deliberately omitted from default JSON serialization.
type QuestionOption struct {
	ID        int64  `json:"id"`
	Key       string `json:"key"`
	Text      string `json:"text"`
	IsCorrect bool   `json:"-"`
}

// CommonMistake describes a common incorrect answer and its explanation.
type CommonMistake struct {
	Text        string `json:"text"`
	Explanation string `json:"explanation"`
}

// BiblePassage is a Scripture reference attached to a question.
type BiblePassage struct {
	ID              int64   `json:"id"`
	BookName        string  `json:"book_name"`
	Chapter         int     `json:"chapter"`
	StartVerse      int     `json:"start_verse"`
	EndVerse        int     `json:"end_verse"`
	TranslationName *string `json:"translation_name,omitempty"`
	PassageText     *string `json:"passage_text,omitempty"`
	SourceNote      *string `json:"source_note,omitempty"`
}

// LessonQuestion contains the stored content of a question. Grading fields
// must be mapped to dedicated staff/learning DTOs and must not be exposed by
// learner-facing HTTP handlers.
type LessonQuestion struct {
	ID                  int64               `json:"id"`
	LessonVersionID     int64               `json:"lesson_version_id"`
	QuestionNumber      int                 `json:"question_number"`
	Prompt              string              `json:"prompt"`
	ExpectedAnswer      string              `json:"-"`
	AnswerType          string              `json:"answer_type"`
	ExpectedExplanation *string             `json:"-"`
	Note                *string              `json:"-"`
	Criteria            []QuestionCriterion `json:"-"`
	CommonMistakes      []CommonMistake     `json:"-"`
	BiblePassages       []BiblePassage      `json:"-"`
	Options             []QuestionOption    `json:"options"`
	CreatedAt           time.Time           `json:"created_at"`
	UpdatedAt           time.Time           `json:"updated_at"`
}
