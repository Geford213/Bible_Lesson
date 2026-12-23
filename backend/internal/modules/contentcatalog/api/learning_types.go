package api

import "time"

// CourseLesson is a lesson entry in a published course, identified by its
// immutable published version.
type CourseLesson struct {
	CourseTitle     string
	LessonID        int64
	LessonVersionID int64
	VersionNumber   int
	Position        int
	Title           string
	PublishedAt     time.Time
}

// LessonVersion is one immutable published or archived version. Consumers
// must use the requested version ID rather than substituting the latest one.
type LessonVersion struct {
	ID               int64      `json:"id"`
	LessonID         int64      `json:"lesson_id"`
	VersionNumber    int        `json:"version_number"`
	Title            string     `json:"title"`
	Description      *string    `json:"description,omitempty"`
	Status           string     `json:"status"`
	CreatedByStaffID *int64     `json:"created_by_staff_id,omitempty"`
	CreatedAt        time.Time  `json:"created_at"`
	PublishedAt      *time.Time `json:"published_at,omitempty"`
}

// LearningQuestion contains the immutable answer and grading materials needed
// by the trusted Learning module. It must not be used as a learner response.
type LearningQuestion struct {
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
