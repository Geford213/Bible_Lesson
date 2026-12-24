package api

import (
	"context"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/application"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/domain"
)

// Learning is the stable in-process contract for HTTP, Telegram and peer
// modules. Inbound adapters must not depend on Learning application internals.
type Learning interface {
	StartCourseRun(context.Context, StartCourseRunCommand) (CourseRun, error)
	GetOpenableCourseRunLesson(context.Context, OpenCourseRunLessonCommand) (CourseRunLesson, error)
}

type learningFacade struct {
	startCourseRun *application.StartCourseRunService
	openLesson     *application.OpenCourseRunLessonService
}

// NewLearning builds the public module API from Learning application services.
// Both use cases are required so the facade cannot expose a partially wired API.
func NewLearning(
	startCourseRun *application.StartCourseRunService,
	openLesson *application.OpenCourseRunLessonService,
) Learning {
	if startCourseRun == nil || openLesson == nil {
		return nil
	}
	return &learningFacade{startCourseRun: startCourseRun, openLesson: openLesson}
}

func (facade *learningFacade) StartCourseRun(
	ctx context.Context,
	command StartCourseRunCommand,
) (CourseRun, error) {
	if facade == nil || facade.startCourseRun == nil {
		return CourseRun{}, ErrInvalidState
	}

	studentID, err := domain.NewStudentID(command.StudentID)
	if err != nil {
		return CourseRun{}, mapError(err)
	}
	courseID, err := domain.NewCourseID(command.CourseID)
	if err != nil {
		return CourseRun{}, mapError(err)
	}
	mode, err := domain.ParseCourseRunMode(command.Mode)
	if err != nil {
		return CourseRun{}, mapError(err)
	}

	run, err := facade.startCourseRun.Start(ctx, application.StartCourseRunCommand{
		StudentID: studentID, CourseID: courseID, RequestedMode: mode,
	})
	if err != nil {
		return mapCourseRun(run), mapError(err)
	}
	return mapCourseRun(run), nil
}

func (facade *learningFacade) GetOpenableCourseRunLesson(
	ctx context.Context,
	command OpenCourseRunLessonCommand,
) (CourseRunLesson, error) {
	if facade == nil || facade.openLesson == nil {
		return CourseRunLesson{}, ErrInvalidState
	}

	studentID, err := domain.NewStudentID(command.StudentID)
	if err != nil {
		return CourseRunLesson{}, mapError(err)
	}
	courseRunID, err := domain.NewCourseRunID(command.CourseRunID)
	if err != nil {
		return CourseRunLesson{}, mapError(err)
	}
	lessonID, err := domain.NewLessonID(command.LessonID)
	if err != nil {
		return CourseRunLesson{}, mapError(err)
	}

	lesson, err := facade.openLesson.GetOpenableLesson(ctx, studentID, courseRunID, lessonID)
	if err != nil {
		return CourseRunLesson{}, mapError(err)
	}
	return mapCourseRunLesson(lesson), nil
}

func mapCourseRun(source domain.CourseRun) CourseRun {
	lessons := source.Snapshot().Lessons()
	result := CourseRun{
		ID:        int64(source.ID()),
		StudentID: int64(source.StudentID()),
		CourseID:  int64(source.CourseID()),
		RunNumber: int(source.RunNumber()),
		Mode:      string(source.Mode()),
		Status:    string(source.Status()),
		Lessons:   make([]CourseRunLesson, 0, len(lessons)),
	}
	for _, lesson := range lessons {
		result.Lessons = append(result.Lessons, mapCourseRunLesson(lesson))
	}
	return result
}

func mapCourseRunLesson(source domain.CourseRunLesson) CourseRunLesson {
	return CourseRunLesson{
		LessonID:        int64(source.LessonID()),
		LessonVersionID: int64(source.LessonVersionID()),
		Position:        int(source.Position()),
	}
}

var _ Learning = (*learningFacade)(nil)
