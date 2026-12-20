package service

import (
	"context"
	"errors"
	"testing"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

type sequenceOrderStudentStore struct {
	student domain.Student
}

func (s sequenceOrderStudentStore) EnsureByTelegramID(context.Context, domain.EnsureStudentParams) (domain.Student, error) {
	return s.student, nil
}
func (s sequenceOrderStudentStore) GetByID(context.Context, int64) (domain.Student, error) {
	return s.student, nil
}
func (s sequenceOrderStudentStore) GetByTelegramID(context.Context, int64) (domain.Student, error) {
	return s.student, nil
}
func (s sequenceOrderStudentStore) UpdateProfile(context.Context, domain.UpdateStudentProfileParams) (domain.Student, error) {
	return s.student, nil
}

type sequenceOrderCourseRunStore struct {
	run     domain.CourseEnrollmentProgress
	lesson  domain.Lesson
	lessons []domain.CourseEnrollmentLesson
}

func (s *sequenceOrderCourseRunStore) Start(context.Context, int64, int64, string) (domain.CourseEnrollmentProgress, error) {
	return s.run, nil
}
func (s *sequenceOrderCourseRunStore) GetActiveForStudent(context.Context, int64) (domain.CourseEnrollmentProgress, error) {
	return s.run, nil
}
func (s *sequenceOrderCourseRunStore) GetForStudent(_ context.Context, studentID, runID int64) (domain.CourseEnrollmentProgress, error) {
	if s.run.Enrollment.StudentID != studentID || s.run.Enrollment.ID != runID {
		return domain.CourseEnrollmentProgress{}, domain.ErrNotFound
	}
	return s.run, nil
}
func (s *sequenceOrderCourseRunStore) GetLessonForRun(_ context.Context, studentID, runID, lessonID int64) (domain.Lesson, error) {
	if s.run.Enrollment.StudentID != studentID || s.run.Enrollment.ID != runID || s.lesson.ID != lessonID {
		return domain.Lesson{}, domain.ErrNotFound
	}
	return s.lesson, nil
}
func (s *sequenceOrderCourseRunStore) ListLessons(_ context.Context, studentID, runID int64) ([]domain.CourseEnrollmentLesson, error) {
	if s.run.Enrollment.StudentID != studentID || s.run.Enrollment.ID != runID {
		return nil, domain.ErrNotFound
	}
	return append([]domain.CourseEnrollmentLesson(nil), s.lessons...), nil
}

type sequenceOrderEnrollmentStore struct {
	startCalls int
	enrollment domain.Enrollment
}

func (s *sequenceOrderEnrollmentStore) Start(_ context.Context, params domain.StartEnrollmentParams) (domain.Enrollment, error) {
	s.startCalls++
	s.enrollment = domain.Enrollment{
		ID: 900, StudentID: params.StudentID, LessonID: params.LessonID,
		LessonVersionID: params.LessonVersionID, Mode: params.Mode, Status: "in_progress",
	}
	return s.enrollment, nil
}
func (s *sequenceOrderEnrollmentStore) GetByIDForStudent(context.Context, int64, int64) (domain.Enrollment, error) {
	return s.enrollment, nil
}
func (s *sequenceOrderEnrollmentStore) GetProgress(context.Context, int64, int64) (domain.Progress, error) {
	return domain.Progress{Enrollment: s.enrollment}, nil
}
func (s *sequenceOrderEnrollmentStore) SetCurrentQuestion(context.Context, int64, int64, int64) error {
	return nil
}
func (s *sequenceOrderEnrollmentStore) Complete(context.Context, int64, int64) (domain.Enrollment, error) {
	return s.enrollment, nil
}

func newSequenceOrderLearning(previousStatus string) (*LearningService, *sequenceOrderEnrollmentStore) {
	const studentID, runID, courseID, firstLessonID, secondLessonID = int64(7), int64(55), int64(8), int64(11), int64(22)
	runStore := &sequenceOrderCourseRunStore{
		run: domain.CourseEnrollmentProgress{Enrollment: domain.CourseEnrollment{
			ID: runID, StudentID: studentID, CourseID: courseID, Mode: "ai", Status: "in_progress",
		}},
		lesson: domain.Lesson{ID: secondLessonID, CourseID: courseID, LessonVersionID: 42, QuestionCount: 2},
		lessons: []domain.CourseEnrollmentLesson{
			{LessonID: firstLessonID, Position: 1, Status: previousStatus},
			{LessonID: secondLessonID, Position: 2, Status: "not_started"},
		},
	}
	enrollmentStore := &sequenceOrderEnrollmentStore{}
	return NewLearningService(
		sequenceOrderStudentStore{student: domain.Student{ID: studentID, AccountStatus: "active"}},
		nil, nil, enrollmentStore, nil, runStore,
	), enrollmentStore
}

func TestStartLessonForCourseRequiresPreviousLessonsToBeCompleted(t *testing.T) {
	for _, previousStatus := range []string{"not_started", "in_progress"} {
		t.Run(previousStatus, func(t *testing.T) {
			learning, enrollments := newSequenceOrderLearning(previousStatus)
			_, err := learning.StartLessonForCourse(context.Background(), 7, 55, 8, 22)
			if !errors.Is(err, domain.ErrInvalidState) {
				t.Fatalf("ожидалась блокировка следующего урока, получена ошибка: %v", err)
			}
			if enrollments.startCalls != 0 {
				t.Fatalf("запуск второго урока был создан до завершения первого: вызовов Start=%d", enrollments.startCalls)
			}
		})
	}
}

func TestStartLessonForCourseAllowsNextLessonAfterPreviousCompletion(t *testing.T) {
	learning, enrollments := newSequenceOrderLearning("completed")
	_, err := learning.StartLessonForCourse(context.Background(), 7, 55, 8, 22)
	if err != nil {
		t.Fatalf("второй урок должен открываться после завершения первого: %v", err)
	}
	if enrollments.startCalls != 1 {
		t.Fatalf("ожидался один запуск второго урока, получено: %d", enrollments.startCalls)
	}
}
