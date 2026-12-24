package api

import (
	"context"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/application"
)

// LearningContent is the trusted in-process contract used by Learning to
// create course-run snapshots and evaluate answers against immutable content.
// Its grading fields must never be copied into learner-facing responses.
type LearningContent interface {
	GetPublishedCourseByID(context.Context, int64) (Course, error)
	ListPublishedCourseLessons(context.Context, int64) ([]CourseLesson, error)
	GetLessonVersionByID(context.Context, int64, int64) (LessonVersion, error)
	ListQuestionsForVersion(context.Context, int64) ([]LearningQuestion, error)
}

// CourseRunSnapshotReader is an optional extension to LearningContent. Keeping
// it separate preserves compatibility with existing LearningContent
// implementations while exposing the atomic course-run snapshot operation.
type CourseRunSnapshotReader interface {
	GetPublishedCourseRunSnapshot(context.Context, int64) (CourseRunSnapshot, error)
}

type learningContentFacade struct {
	service *application.LearningContentService
}

// NewLearningContent adapts immutable catalog content to Learning's public
// module contract.
func NewLearningContent(service *application.LearningContentService) LearningContent {
	if service == nil {
		return nil
	}
	return &learningContentFacade{service: service}
}

func (f *learningContentFacade) GetPublishedCourseByID(ctx context.Context, courseID int64) (Course, error) {
	if f == nil || f.service == nil {
		return Course{}, ErrInvalidState
	}
	value, err := f.service.GetPublishedCourseByID(ctx, courseID)
	if err != nil {
		return Course{}, mapError(err)
	}
	return mapCourse(value), nil
}

func (f *learningContentFacade) ListPublishedCourseLessons(ctx context.Context, courseID int64) ([]CourseLesson, error) {
	if f == nil || f.service == nil {
		return nil, ErrInvalidState
	}
	values, err := f.service.ListPublishedCourseLessons(ctx, courseID)
	if err != nil {
		return nil, mapError(err)
	}
	result := make([]CourseLesson, 0, len(values))
	for _, value := range values {
		result = append(result, CourseLesson{
			CourseTitle: value.CourseTitle, LessonID: value.LessonID,
			LessonVersionID: value.LessonVersionID, VersionNumber: value.VersionNumber,
			Position: value.Position, Title: value.Title, PublishedAt: value.PublishedAt,
		})
	}
	return result, nil
}

// GetPublishedCourseRunSnapshot returns one public metadata-only projection for
// creating a new run. Grading materials are not part of this DTO.
func (f *learningContentFacade) GetPublishedCourseRunSnapshot(
	ctx context.Context,
	courseID int64,
) (CourseRunSnapshot, error) {
	if f == nil || f.service == nil {
		return CourseRunSnapshot{}, ErrInvalidState
	}
	course, lessons, err := f.service.GetPublishedCourseRunSnapshot(ctx, courseID)
	if err != nil {
		return CourseRunSnapshot{}, mapError(err)
	}

	result := CourseRunSnapshot{
		CourseID: course.ID, CourseTitle: course.Title,
		Lessons: make([]CourseRunSnapshotLesson, 0, len(lessons)),
	}
	for _, lesson := range lessons {
		result.Lessons = append(result.Lessons, CourseRunSnapshotLesson{
			LessonID: lesson.ID, LessonVersionID: lesson.LessonVersionID,
			VersionNumber: lesson.VersionNumber, Position: lesson.Position,
			Title: lesson.Title, QuestionCount: lesson.QuestionCount,
		})
	}
	return result, nil
}

func (f *learningContentFacade) GetLessonVersionByID(
	ctx context.Context,
	lessonID, versionID int64,
) (LessonVersion, error) {
	if f == nil || f.service == nil {
		return LessonVersion{}, ErrInvalidState
	}
	value, err := f.service.GetLessonVersionByID(ctx, lessonID, versionID)
	if err != nil {
		return LessonVersion{}, mapError(err)
	}
	return LessonVersion{
		ID: value.ID, LessonID: value.LessonID, VersionNumber: value.VersionNumber,
		Title: value.Title, Description: cloneString(value.Description), Status: value.Status,
		CreatedByStaffID: cloneInt64(value.CreatedByStaffID),
		CreatedAt:        value.CreatedAt, PublishedAt: cloneTime(value.PublishedAt),
	}, nil
}

func (f *learningContentFacade) ListQuestionsForVersion(
	ctx context.Context,
	versionID int64,
) ([]LearningQuestion, error) {
	if f == nil || f.service == nil {
		return nil, ErrInvalidState
	}
	values, err := f.service.ListQuestionsForVersion(ctx, versionID)
	if err != nil {
		return nil, mapError(err)
	}
	result := make([]LearningQuestion, 0, len(values))
	for _, value := range values {
		staff := mapStaffQuestion(value)
		result = append(result, LearningQuestion{
			ID: staff.ID, LessonVersionID: staff.LessonVersionID,
			QuestionNumber: staff.QuestionNumber, Prompt: staff.Prompt,
			ExpectedAnswer: staff.ExpectedAnswer, AnswerType: staff.AnswerType,
			ExpectedExplanation: cloneString(staff.ExpectedExplanation),
			Note:                cloneString(staff.Note), Criteria: staff.Criteria,
			CommonMistakes: staff.CommonMistakes, BiblePassages: staff.BiblePassages,
			Options: staff.Options, CreatedAt: staff.CreatedAt, UpdatedAt: staff.UpdatedAt,
		})
	}
	return result, nil
}

func cloneInt64(value *int64) *int64 {
	if value == nil {
		return nil
	}
	cloned := *value
	return &cloned
}

var (
	_ LearningContent          = (*learningContentFacade)(nil)
	_ CourseRunSnapshotReader = (*learningContentFacade)(nil)
)
