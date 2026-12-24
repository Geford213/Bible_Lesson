package service

import (
	"context"
	"testing"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

func TestStartLessonForCourseAllowsFirstLessonBeforeAnyLessonIsCompleted(t *testing.T) {
	const studentID, courseRunID, courseID = int64(7), int64(55), int64(8)
	const firstLessonID, secondLessonID, lessonVersionID = int64(11), int64(22), int64(42)

	runStore := &sequenceOrderCourseRunStore{
		run: domain.CourseEnrollmentProgress{
			Enrollment: domain.CourseEnrollment{
				ID: courseRunID, StudentID: studentID, CourseID: courseID,
				Mode: "ai", Status: "in_progress",
			},
			TotalLessons: 2, RemainingLessons: 2,
		},
		lesson: domain.Lesson{
			ID: firstLessonID, CourseID: courseID,
			LessonVersionID: lessonVersionID, QuestionCount: 2,
		},
		lessons: []domain.CourseEnrollmentLesson{
			{LessonID: firstLessonID, LessonVersionID: lessonVersionID, Position: 1, Status: "not_started"},
			{LessonID: secondLessonID, LessonVersionID: 43, Position: 2, Status: "not_started"},
		},
	}
	enrollments := &sequenceOrderEnrollmentStore{}
	learning := NewLearningService(
		sequenceOrderStudentStore{student: domain.Student{
			ID: studentID, AccountStatus: "active",
		}},
		nil, nil, enrollments, nil, runStore,
	)

	progress, err := learning.StartLessonForCourse(
		context.Background(), studentID, courseRunID, courseID, firstLessonID,
	)
	if err != nil {
		t.Fatalf("первый урок должен быть доступен до завершения предыдущих уроков: %v", err)
	}
	if enrollments.startCalls != 1 {
		t.Fatalf("ожидался один запуск первого урока, получено %d", enrollments.startCalls)
	}
	if progress.Enrollment.LessonID != firstLessonID ||
		progress.Enrollment.Mode != "ai" ||
		progress.Enrollment.Status != "in_progress" {
		t.Fatalf("первый урок создан с неожиданными параметрами: %+v", progress.Enrollment)
	}
}
