package repository

import legacy "github.com/Quantum103/Telegramm-Bot/backend/internal/domain"

// Compatibility aliases used by existing repository integration fixtures.
// They now resolve to Learning/legacy DTOs while storage is provided by the
// Content Catalog module test adapter.
type (
	PublishedLesson   = legacy.CourseLesson
	QuestionCriterion = legacy.QuestionCriterion
	QuestionOption    = legacy.QuestionOption
	CommonMistake     = legacy.CommonMistake
	BiblePassage      = legacy.BiblePassage
	LessonQuestion    = legacy.LessonQuestion
)
