package api

import (
	"context"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/application"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/domain"
)

// Learning is the stable in-process API exposed to HTTP, Telegram and other
// modules. Inbound adapters must not depend on Learning application internals.
type Learning interface {
	StartCourseRun(context.Context, StartCourseRunCommand) (CourseRun, error)
}

type learningFacade struct {
	startCourseRun *application.StartCourseRun
}

// NewLearning builds the public Learning contract from application use cases.
// A nil use case returns nil so Composition Root configuration errors remain
// visible instead of producing a partially-operational facade.
func NewLearning(startCourseRun *application.StartCourseRun) Learning {
	if startCourseRun == nil {
		return nil
	}
	return &learningFacade{startCourseRun: startCourseRun}
}

func (facade *learningFacade) StartCourseRun(
	ctx context.Context,
	command StartCourseRunCommand,
) (CourseRun, error) {
	if facade == nil || facade.startCourseRun == nil {
		return CourseRun{}, ErrInvalidState
	}

	run, err := facade.startCourseRun.Execute(ctx, application.StartCourseRunCommand{
		StudentID: command.StudentID,
		CourseID:  command.CourseID,
		Mode:      command.Mode,
	})
	return mapCourseRun(run), mapError(err)
}

func mapCourseRun(source domain.CourseRun) CourseRun {
	result := CourseRun{
		ID:        int64(source.ID()),
		StudentID: int64(source.StudentID()),
		CourseID:  int64(source.CourseID()),
		RunNumber: int(source.RunNumber()),
		Mode:      string(source.Mode()),
		Status:    string(source.Status()),
		Lessons:   make([]CourseRunLesson, 0, source.Snapshot().Len()),
	}
	for _, lesson := range source.Snapshot().Lessons() {
		result.Lessons = append(result.Lessons, CourseRunLesson{
			LessonID:        int64(lesson.LessonID()),
			LessonVersionID: int64(lesson.LessonVersionID()),
			Position:        int(lesson.Position()),
		})
	}
	return result
}

var _ Learning = (*learningFacade)(nil)
