package domain

import "time"

// Course is the catalog representation of a course.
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
// Nested categories are intentionally not modelled: the current schema has no
// parent relationship.
type CourseCategory struct {
	ID          int64  `json:"id"`
	Title       string `json:"title"`
	SortOrder   int    `json:"sort_order"`
	CourseCount int    `json:"course_count"`
}

// CourseLesson is a projection of a lesson in a published course.
type CourseLesson struct {
	CourseTitle     string
	LessonID        int64
	LessonVersionID int64
	VersionNumber   int
	Position        int
	Title           string
	PublishedAt     time.Time
}

// CourseStatuses are the persisted lifecycle values used by the catalog.
const (
	CourseStatusDraft     = "draft"
	CourseStatusPublished = "published"
	CourseStatusArchived  = "archived"
)

// CanAcceptLessons reports whether the existing authoring rules allow a
// lesson to be added to this course. Published courses may be extended.
func (c Course) CanAcceptLessons() bool {
	return c.Status == CourseStatusDraft || c.Status == CourseStatusPublished
}

// IsPublished reports whether the course is visible in the learner catalog.
func (c Course) IsPublished() bool {
	return c.Status == CourseStatusPublished
}
