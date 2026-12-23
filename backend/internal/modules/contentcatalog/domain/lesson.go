package domain

import "time"

// Lesson is the legacy-compatible lesson projection returned by catalog and
// Learning queries. Version-specific data is identified by LessonVersionID.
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

// LessonVersion represents one immutable published/archive snapshot or an
// editable draft belonging to a lesson.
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

// LessonVersionStatuses are the persisted lifecycle values.
const (
	LessonVersionStatusDraft     = "draft"
	LessonVersionStatusPublished = "published"
	LessonVersionStatusArchived  = "archived"
)

// CanEdit reports whether content in this version can be changed.
func (v LessonVersion) CanEdit() bool {
	return v.Status == LessonVersionStatusDraft
}

// CanPublish reports whether a publish request is accepted. Publishing an
// already published version is intentionally idempotent in the current API.
func (v LessonVersion) CanPublish() bool {
	return v.Status == LessonVersionStatusDraft || v.Status == LessonVersionStatusPublished
}

// CanArchive reports whether the current published version can be replaced
// by a newer publication.
func (v LessonVersion) CanArchive() bool {
	return v.Status == LessonVersionStatusPublished
}

// StaffLesson is the latest lesson version as exposed to authenticated staff.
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

// LessonDetail is the detail projection used by the existing catalog service.
type LessonDetail struct {
	Lesson    Lesson
	Questions []LessonQuestion
}
