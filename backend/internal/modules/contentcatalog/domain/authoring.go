package domain

// CreateCourseParams describes the data required to create a draft course.
type CreateCourseParams struct {
	CategoryID       int64
	Slug             string
	Title            string
	Description      *string
	CreatedByStaffID int64
}

// CreateLessonParams creates a lesson and its first draft version.
type CreateLessonParams struct {
	CourseID         int64
	Title            string
	Description      *string
	CreatedByStaffID int64
}

// CreateQuestionParams contains author-supplied question content.
type CreateQuestionParams struct {
	LessonVersionID     int64
	QuestionNumber      int
	Prompt              string
	ExpectedAnswer      string
	AnswerType          string
	ExpectedExplanation *string
	Note                *string
	Criteria            []QuestionCriterionInput
	Options             []QuestionOptionInput
	CommonMistakes      []CommonMistake
	BiblePassages       []BiblePassageInput
	CreatedByStaffID    int64
}

type QuestionCriterionInput struct {
	Key         string
	Description string
	Weight      float64
	Required    *bool
}

type QuestionOptionInput struct {
	Key       string
	Text      string
	IsCorrect bool
}

type BiblePassageInput struct {
	BookName        string
	Chapter         int
	StartVerse      int
	EndVerse        int
	TranslationName *string
	PassageText     *string
	SourceNote      *string
}

// ImportDraftLessonParams is the command persisted atomically as one draft
// lesson with all imported questions and source materials.
type ImportDraftLessonParams struct {
	CourseID         int64
	Title            string
	Description      *string
	Questions        []ImportDraftQuestionParams
	CreatedByStaffID int64
}

type ImportDraftQuestionParams struct {
	Number              int
	Prompt              string
	AnswerType          string
	ExpectedAnswer      string
	ExpectedExplanation *string
	Note                *string
	Options             []ImportDraftOptionInput
	BiblePassages       []BiblePassageInput
}

type ImportDraftOptionInput struct {
	Text      string
	IsCorrect bool
}

// ImportedLessonContent is the validated document content produced by a
// document parser before the caller adds course and staff identity.
type ImportedLessonContent struct {
	Title       string
	Description *string
	Questions   []ImportDraftQuestionParams
}
