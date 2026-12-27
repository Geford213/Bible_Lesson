package models

import "time"

// StudentProfile contains fields owned by User Service that are shown in the student cabinet.
type StudentProfile struct {
	RegisteredAt time.Time `json:"registered_at"`
	UnreadConversationMessages int `json:"unread_conversation_messages"`
}

// LearningCabinet contains course progress owned by Lessons Service.
type LearningCabinet struct {
	CompletedCourses int `json:"completed_courses"`
	CompletedLessons int `json:"completed_lessons"`
	Courses []StudentCabinetCourse `json:"courses"`
}
