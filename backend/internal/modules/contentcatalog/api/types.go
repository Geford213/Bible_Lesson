package api

import "time"

// Course is the stable module-facing projection of a course.
type Course struct {
	ID            int64      `json:"id"`
	CategoryID    int64      `json:"category_id"`
	CategoryTitle string     `json:"category_title"`
	Slug          string     `json:"slug"`
	Title         string     `json:"title"`
	Description   *string    `json:"description,omitempty"`
	Status        string     `json:"status"`
	PublishedAt   *time.Time `json:"published_at,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
	LessonCount   int        `json:"lesson_count"`
}

// CourseCategory groups courses in the current flat catalog hierarchy.
type CourseCategory struct {
	ID          int64  `json:"id"`
	Title       string `json:"title"`
	SortOrder   int    `json:"sort_order"`
	CourseCount int    `json:"course_count"`
}

// Lesson is the published lesson projection visible to learners.
type Lesson struct {
	ID              int64      `json:"id"`
	CourseID        int64      `json:"course_id"`
	CourseTitle     string     `json:"course_title"`
	Position        int        `json:"position"`
	LessonVersionID int64      `json:"lesson_version_id"`
	VersionNumber   int        `json:"version_number"`
	Title           string     `json:"title"`
	Description     *string    `json:"description,omitempty"`
	PublishedAt     *time.Time `json:"published_at,omitempty"`
	QuestionCount   int        `json:"question_count"`
}

// StaffLesson is the latest lesson version, including lifecycle status, for
// authenticated staff use cases.
type StaffLesson struct {
	ID              int64      `json:"id"`
	CourseID        int64      `json:"course_id"`
	CourseTitle     string     `json:"course_title"`
	Position        int        `json:"position"`
	LessonVersionID int64      `json:"lesson_version_id"`
	VersionNumber   int        `json:"version_number"`
	VersionStatus   string     `json:"version_status"`
	Title           string     `json:"title"`
	Description     *string    `json:"description,omitempty"`
	PublishedAt     *time.Time `json:"published_at,omitempty"`
	QuestionCount   int        `json:"question_count"`
}

// LessonDetail is the learner-safe detail projection. Question DTOs returned
// here deliberately omit expected answers, grading criteria and staff notes.
type LessonDetail struct {
	Lesson    Lesson           `json:"lesson"`
	Questions []LessonQuestion `json:"questions"`
}

// LessonQuestion contains only material safe for a learner-facing catalog
// response. Correctness is never part of this projection.
type LessonQuestion struct {
	ID              int64            `json:"id"`
	LessonVersionID int64            `json:"lesson_version_id"`
	QuestionNumber  int              `json:"question_number"`
	Prompt          string           `json:"prompt"`
	AnswerType      string           `json:"answer_type"`
	Options         []QuestionOption `json:"options"`
	CreatedAt       time.Time        `json:"created_at"`
	UpdatedAt       time.Time        `json:"updated_at"`
}

// StaffQuestion is the authenticated authoring projection. It is separate
// from LessonQuestion so internal grading materials cannot be accidentally
// added to learner responses.
type StaffQuestion struct {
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

// QuestionOption is shared by learner and staff projections. IsCorrect is
// available to trusted in-process authoring callers but is never serialized.
type QuestionOption struct {
	ID        int64  `json:"id"`
	Key       string `json:"key"`
	Text      string `json:"text"`
	IsCorrect bool   `json:"-"`
}

// QuestionCriterion describes an authoring/grading criterion.
type QuestionCriterion struct {
	Key         string  `json:"key"`
	Description string  `json:"description"`
	Weight      float64 `json:"weight"`
	Required    bool    `json:"required"`
}

// CommonMistake describes a common incorrect answer and its explanation.
type CommonMistake struct {
	Text        string `json:"text"`
	Explanation string `json:"explanation"`
}

// BiblePassage is a Scripture reference attached to an authored question.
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

// CreateCourseCommand contains the input required to create a draft course.
type CreateCourseCommand struct {
	CategoryID       int64
	Slug             string
	Title            string
	Description      *string
	CreatedByStaffID int64
}

// CreateLessonCommand creates a lesson and its first draft version.
type CreateLessonCommand struct {
	CourseID         int64
	Title            string
	Description      *string
	CreatedByStaffID int64
}

// CreateQuestionCommand contains author-supplied question content.
type CreateQuestionCommand struct {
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

// QuestionCriterionInput contains one optional grading criterion.
type QuestionCriterionInput struct {
	Key         string
	Description string
	Weight      float64
	Required    *bool
}

// QuestionOptionInput contains one answer option and its correctness flag.
type QuestionOptionInput struct {
	Key       string
	Text      string
	IsCorrect bool
}

// BiblePassageInput contains one Scripture reference for a question.
type BiblePassageInput struct {
	BookName        string
	Chapter         int
	StartVerse      int
	EndVerse        int
	TranslationName *string
	PassageText     *string
	SourceNote      *string
}

// ImportDraftLessonCommand is persisted as one draft lesson with all imported
// questions and source materials in a single application operation.
type ImportDraftLessonCommand struct {
	CourseID         int64
	Title            string
	Description      *string
	Questions        []ImportDraftQuestionCommand
	CreatedByStaffID int64
}

// ImportDraftQuestionCommand is one question in an imported lesson.
type ImportDraftQuestionCommand struct {
	Number              int
	Prompt              string
	AnswerType          string
	ExpectedAnswer      string
	ExpectedExplanation *string
	Note                *string
	Options             []ImportDraftOptionInput
	BiblePassages       []BiblePassageInput
}

// ImportDraftOptionInput contains the visible text and correctness of one
// imported answer option.
type ImportDraftOptionInput struct {
	Text      string
	IsCorrect bool
}
