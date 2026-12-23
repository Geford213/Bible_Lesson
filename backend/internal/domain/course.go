package domain

import "time"

// Course описывает курс, доступный ученику после публикации.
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

// CourseCategory группирует курсы в каталоге для учеников и сотрудников.
type CourseCategory struct {
	ID          int64  `json:"id"`
	Title       string `json:"title"`
	SortOrder   int    `json:"sort_order"`
	CourseCount int    `json:"course_count"`
}

// CourseLesson — проекция урока внутри опубликованного курса.
type CourseLesson struct {
	CourseTitle     string
	LessonID        int64
	LessonVersionID int64
	VersionNumber   int
	Position        int
	Title           string
	PublishedAt     time.Time
}
