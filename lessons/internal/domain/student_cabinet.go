package domain

import "time"

// StudentCabinet содержит краткую статистику и последние состояния курсов ученика.
type StudentCabinet struct {
	RegisteredAt               time.Time `+"`json:"registered_at"`"+`
	CompletedCourses           int `+"`json:"completed_courses"`"+`
	CompletedLessons           int `+"`json:"completed_lessons"`"+`
	UnreadConversationMessages int `+"`json:"unread_conversation_messages"`"+`
	Courses                    []StudentCabinetCourse `+"`json:"courses"`"+`
}

// StudentCabinetCourse описывает последний запуск одного курса.
type StudentCabinetCourse struct {
	CourseID             int64 `+"`json:"course_id"`"+`
	Title                string `+"`json:"title"`"+`
	Mode                 string `+"`json:"mode"`"+`
	Status               string `+"`json:"status"`"+`
	TotalLessons         int `+"`json:"total_lessons"`"+`
	CompletedLessons     int `+"`json:"completed_lessons"`"+`
	PendingReviews       int `+"`json:"pending_reviews"`"+`
	NeedsRevisionAnswers int `+"`json:"needs_revision_answers"`"+`
}
