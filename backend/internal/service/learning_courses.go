package service

import (
	"context"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

// StartLesson сохраняет совместимость со старыми вызовами. В production-режиме
// урок всегда открывается внутри отдельного запуска курса с сохранённым режимом.
func (s *LearningService) StartLesson(ctx context.Context, studentID, lessonID int64, mode string) (domain.Progress, error) {
	if studentID <= 0 || lessonID <= 0 || (mode != "ai" && mode != "curator") {
		return domain.Progress{}, domain.ErrInvalidInput
	}
	lesson, err := s.courses.GetPublishedLessonByID(ctx, lessonID)
	if err != nil {
		return domain.Progress{}, err
	}
	if s.courseEnrollments != nil {
		return s.StartLessonInCourse(ctx, studentID, lesson.CourseID, lessonID, mode)
	}
	if err := s.requireActiveStudent(ctx, studentID); err != nil {
		return domain.Progress{}, err
	}
	enrollment, err := s.enrollments.Start(ctx, domain.StartEnrollmentParams{
		StudentID: studentID, LessonID: lesson.ID,
		LessonVersionID: lesson.LessonVersionID, Mode: mode,
	})
	if err != nil {
		return domain.Progress{}, err
	}
	if enrollment.Status == "cancelled" {
		return domain.Progress{}, domain.ErrInvalidState
	}
	return s.loadInitialProgress(ctx, studentID, enrollment.ID)
}

// StartLessonInCourse проверяет принадлежность урока конкретному курсу и использует
// только режим, сохранённый в course_enrollments.
func (s *LearningService) StartLessonInCourse(
	ctx context.Context,
	studentID, courseID, lessonID int64,
	mode string,
) (domain.Progress, error) {
	if studentID <= 0 || courseID <= 0 || lessonID <= 0 ||
		(mode != "ai" && mode != "curator") {
		return domain.Progress{}, domain.ErrInvalidInput
	}
	if err := s.requireActiveStudent(ctx, studentID); err != nil {
		return domain.Progress{}, err
	}
	if s.courseEnrollments == nil {
		return domain.Progress{}, domain.ErrInvalidState
	}
	lesson, err := s.courses.GetPublishedLessonInCourse(ctx, courseID, lessonID)
	if err != nil {
		return domain.Progress{}, err
	}
	run, err := s.StartCourse(ctx, studentID, courseID, mode)
	if err != nil {
		return domain.Progress{}, err
	}
	if run.Enrollment.Status != "in_progress" {
		return domain.Progress{}, domain.ErrInvalidState
	}
	return s.StartLessonForCourse(ctx, studentID, run.Enrollment.ID, courseID, lesson.ID)
}

func (s *LearningService) loadInitialProgress(
	ctx context.Context,
	studentID, enrollmentID int64,
) (domain.Progress, error) {
	progress, err := s.enrollments.GetProgress(ctx, studentID, enrollmentID)
	if err != nil {
		return domain.Progress{}, err
	}
	if progress.Enrollment.CurrentQuestionID == nil && progress.FirstQuestionID != nil {
		if err := s.enrollments.SetCurrentQuestion(ctx, studentID, enrollmentID, *progress.FirstQuestionID); err != nil {
			return domain.Progress{}, err
		}
		progress, err = s.enrollments.GetProgress(ctx, studentID, enrollmentID)
		if err != nil {
			return domain.Progress{}, err
		}
	}
	return progress, nil
}

// StartCourse сохраняет режим и возвращает существующий запуск, если он уже есть.
// При попытке открыть другой курс возвращает ErrActiveCourse вместе с его прогрессом.
func (s *LearningService) StartCourse(
	ctx context.Context,
	studentID, courseID int64,
	mode string,
) (domain.CourseEnrollmentProgress, error) {
	if studentID <= 0 || courseID <= 0 || (mode != "ai" && mode != "curator") {
		return domain.CourseEnrollmentProgress{}, domain.ErrInvalidInput
	}
	if err := s.requireActiveStudent(ctx, studentID); err != nil {
		return domain.CourseEnrollmentProgress{}, err
	}
	if s.courseEnrollments == nil {
		return domain.CourseEnrollmentProgress{}, domain.ErrInvalidState
	}
	return s.courseEnrollments.Start(ctx, studentID, courseID, mode)
}

func (s *LearningService) CourseModePolicy(ctx context.Context, studentID int64) (string, error) {
	if studentID <= 0 {
		return "", domain.ErrInvalidInput
	}
	if s.courseEnrollments == nil {
		return "choice", nil
	}
	reader, ok := s.courseEnrollments.(interface {
		CourseModePolicy(context.Context, int64) (string, error)
	})
	if !ok {
		return "choice", nil
	}
	return reader.CourseModePolicy(ctx, studentID)
}

func (s *LearningService) ActiveCourse(
	ctx context.Context,
	studentID int64,
) (domain.CourseEnrollmentProgress, error) {
	if err := s.requireActiveStudent(ctx, studentID); err != nil {
		return domain.CourseEnrollmentProgress{}, err
	}
	if s.courseEnrollments == nil {
		return domain.CourseEnrollmentProgress{}, domain.ErrInvalidState
	}
	return s.courseEnrollments.GetActiveForStudent(ctx, studentID)
}

func (s *LearningService) CourseLessons(
	ctx context.Context,
	studentID, courseEnrollmentID int64,
) ([]domain.CourseEnrollmentLesson, error) {
	if err := s.requireActiveStudent(ctx, studentID); err != nil {
		return nil, err
	}
	if s.courseEnrollments == nil {
		return nil, domain.ErrInvalidState
	}
	return s.courseEnrollments.ListLessons(ctx, studentID, courseEnrollmentID)
}

// StartLessonForCourse начинает или восстанавливает урок только внутри ранее созданного
// запуска курса. Режим берётся из PostgreSQL и не принимается от клиента.
func (s *LearningService) StartLessonForCourse(
	ctx context.Context,
	studentID, courseEnrollmentID, courseID, lessonID int64,
) (domain.Progress, error) {
	if studentID <= 0 || courseEnrollmentID <= 0 || courseID <= 0 || lessonID <= 0 {
		return domain.Progress{}, domain.ErrInvalidInput
	}
	if err := s.requireActiveStudent(ctx, studentID); err != nil {
		return domain.Progress{}, err
	}
	if s.courseEnrollments == nil {
		return domain.Progress{}, domain.ErrInvalidState
	}
	course, err := s.courseEnrollments.GetForStudent(ctx, studentID, courseEnrollmentID)
	if err != nil {
		return domain.Progress{}, err
	}
	if course.Enrollment.CourseID != courseID || course.Enrollment.Status != "in_progress" {
		return domain.Progress{}, domain.ErrInvalidState
	}
	lesson, err := s.courseEnrollments.GetLessonForRun(ctx, studentID, courseEnrollmentID, lessonID)
	if err != nil {
		return domain.Progress{}, err
	}
	if lesson.CourseID != courseID || lesson.QuestionCount <= 0 {
		return domain.Progress{}, domain.ErrInvalidState
	}

	// A course is completed sequentially: every lesson before the requested one
	// must already be submitted. Checking this in the service also protects direct
	// Mini App requests, Telegram callbacks and referral links.
	courseLessons, err := s.courseEnrollments.ListLessons(ctx, studentID, courseEnrollmentID)
	if err != nil {
		return domain.Progress{}, err
	}
	targetFound := false
	for _, courseLesson := range courseLessons {
		if courseLesson.LessonID == lessonID {
			targetFound = true
			break
		}
		if courseLesson.Status != "completed" {
			return domain.Progress{}, domain.ErrInvalidState
		}
	}
	if !targetFound {
		return domain.Progress{}, domain.ErrInvalidState
	}

	enrollment, err := s.enrollments.Start(ctx, domain.StartEnrollmentParams{
		StudentID: studentID, LessonID: lesson.ID,
		LessonVersionID:    lesson.LessonVersionID,
		CourseEnrollmentID: courseEnrollmentID,
		Mode:               course.Enrollment.Mode,
	})
	if err != nil {
		return domain.Progress{}, err
	}
	if enrollment.Status != "in_progress" {
		return domain.Progress{}, domain.ErrInvalidState
	}
	progress, err := s.enrollments.GetProgress(ctx, studentID, enrollment.ID)
	if err != nil {
		return domain.Progress{}, err
	}
	if progress.Enrollment.CurrentQuestionID == nil && progress.FirstQuestionID != nil {
		if err := s.enrollments.SetCurrentQuestion(ctx, studentID, enrollment.ID, *progress.FirstQuestionID); err != nil {
			return domain.Progress{}, err
		}
		progress, err = s.enrollments.GetProgress(ctx, studentID, enrollment.ID)
		if err != nil {
			return domain.Progress{}, err
		}
	}
	return progress, nil
}

func (s *LearningService) ensureCourseRunActive(ctx context.Context, enrollment domain.Enrollment) error {
	if enrollment.CourseEnrollmentID == nil {
		return nil
	}
	if s.courseEnrollments == nil {
		return domain.ErrInvalidState
	}
	course, err := s.courseEnrollments.GetForStudent(ctx, enrollment.StudentID, *enrollment.CourseEnrollmentID)
	if err != nil {
		return err
	}
	if course.Enrollment.Status != "in_progress" || course.Enrollment.Mode != enrollment.Mode {
		return domain.ErrInvalidState
	}
	lesson, err := s.courseEnrollments.GetLessonForRun(
		ctx, enrollment.StudentID, *enrollment.CourseEnrollmentID, enrollment.LessonID,
	)
	if err != nil {
		return err
	}
	if lesson.LessonVersionID != enrollment.LessonVersionID {
		return domain.ErrInvalidState
	}
	return nil
}
