package models

import "time"

// Lesson описывает опубликованную версию урока, выбранную для ученика.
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

// QuestionCriterion используется только внутренней проверкой и не отдаётся ученику.
type QuestionCriterion struct {
	Key         string  `json:"key"`
	Description string  `json:"description"`
	Weight      float64 `json:"weight"`
	Required    bool    `json:"required"`
}

type QuestionOption struct {
	ID        int64  `json:"id"`
	Key       string `json:"key"`
	Text      string `json:"text"`
	IsCorrect bool   `json:"-"`
}

type CommonMistake struct {
	Text        string `json:"text"`
	Explanation string `json:"explanation"`
}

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

// LessonQuestion содержит внутренние материалы; ученические ответы API строятся отдельными DTO.
type LessonQuestion struct {
	ID                  int64               `json:"id"`
	LessonVersionID     int64               `json:"lesson_version_id"`
	QuestionNumber      int                 `json:"question_number"`
	Prompt              string              `json:"prompt"`
	ExpectedAnswer      string              `json:"-"`
	AnswerType          string              `json:"answer_type"`
	ExpectedExplanation *string             `json:"-"`
	Note                *string             `json:"-"`
	Criteria            []QuestionCriterion `json:"-"`
	CommonMistakes      []CommonMistake     `json:"-"`
	BiblePassages       []BiblePassage      `json:"-"`
	Options             []QuestionOption    `json:"options"`
	CreatedAt           time.Time           `json:"created_at"`
	UpdatedAt           time.Time           `json:"updated_at"`
}

type LessonDetail struct {
	Lesson    Lesson           `json:"lesson"`
	Questions []LessonQuestion `json:"questions"`
}
