package api

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/application"
	contentdomain "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/domain"
)

type learningContentReaderStub struct {
	course           contentdomain.Course
	lessons          []contentdomain.CourseLesson
	version          contentdomain.LessonVersion
	questions        []contentdomain.LessonQuestion
	err              error
	requestedLesson  int64
	requestedVersion int64
	requestedCourse  int64
	requestedSet     int64
}

func (s *learningContentReaderStub) GetPublishedCourseByID(_ context.Context, courseID int64) (contentdomain.Course, error) {
	s.requestedCourse = courseID
	return s.course, s.err
}

func (s *learningContentReaderStub) ListPublishedCourseLessons(_ context.Context, courseID int64) ([]contentdomain.CourseLesson, error) {
	s.requestedSet = courseID
	return s.lessons, s.err
}

func (s *learningContentReaderStub) GetLessonVersionByID(
	_ context.Context,
	lessonID, versionID int64,
) (contentdomain.LessonVersion, error) {
	s.requestedLesson, s.requestedVersion = lessonID, versionID
	return s.version, s.err
}

func (s *learningContentReaderStub) ListQuestionsForVersion(_ context.Context, versionID int64) ([]contentdomain.LessonQuestion, error) {
	s.requestedVersion = versionID
	return s.questions, s.err
}

func TestLearningContentFacadeReturnsRequestedArchivedVersion(t *testing.T) {
	createdAt := time.Unix(100, 0).UTC()
	publishedAt := time.Unix(200, 0).UTC()
	reader := &learningContentReaderStub{
		version: contentdomain.LessonVersion{
			ID: 34, LessonID: 12, VersionNumber: 1, Title: "Historical version",
			Status:    contentdomain.LessonVersionStatusArchived,
			CreatedAt: createdAt, PublishedAt: &publishedAt,
		},
	}
	facade := NewLearningContent(application.NewLearningContentService(reader))
	got, err := facade.GetLessonVersionByID(context.Background(), 12, 34)
	if err != nil {
		t.Fatalf("GetLessonVersionByID(): %v", err)
	}
	if reader.requestedLesson != 12 || reader.requestedVersion != 34 {
		t.Fatalf("requested IDs = (%d, %d), want (12, 34)", reader.requestedLesson, reader.requestedVersion)
	}
	if got.ID != 34 || got.LessonID != 12 || got.Status != contentdomain.LessonVersionStatusArchived ||
		got.VersionNumber != 1 || !got.CreatedAt.Equal(createdAt) ||
		got.PublishedAt == nil || !got.PublishedAt.Equal(publishedAt) {
		t.Fatalf("archived immutable version was not preserved: %+v", got)
	}
}

func TestLearningContentFacadePreservesGradingMaterials(t *testing.T) {
	explanation := "stored explanation"
	note := "staff note"
	reader := &learningContentReaderStub{
		questions: []contentdomain.LessonQuestion{{
			ID: 20, LessonVersionID: 34, QuestionNumber: 1, Prompt: "Question?",
			ExpectedAnswer: "expected", ExpectedExplanation: &explanation, Note: &note,
			Criteria:       []contentdomain.QuestionCriterion{{Key: "meaning", Description: "Meaning", Weight: 1, Required: true}},
			CommonMistakes: []contentdomain.CommonMistake{{Text: "wrong", Explanation: "why"}},
			Options:        []contentdomain.QuestionOption{{ID: 22, Key: "A", Text: "Answer", IsCorrect: true}},
		}},
	}
	facade := NewLearningContent(application.NewLearningContentService(reader))
	got, err := facade.ListQuestionsForVersion(context.Background(), 34)
	if err != nil {
		t.Fatalf("ListQuestionsForVersion(): %v", err)
	}
	if reader.requestedVersion != 34 || len(got) != 1 ||
		got[0].ExpectedAnswer != "expected" ||
		got[0].ExpectedExplanation == nil || *got[0].ExpectedExplanation != explanation ||
		got[0].Note == nil || *got[0].Note != note ||
		len(got[0].Criteria) != 1 || len(got[0].CommonMistakes) != 1 ||
		len(got[0].Options) != 1 || !got[0].Options[0].IsCorrect {
		t.Fatalf("Learning contract lost grading materials: %+v", got)
	}
}

func TestLearningContentFacadeMapsStableErrors(t *testing.T) {
	reader := &learningContentReaderStub{err: contentdomain.ErrNotFound}
	facade := NewLearningContent(application.NewLearningContentService(reader))
	_, err := facade.GetLessonVersionByID(context.Background(), 12, 34)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("error = %v, want stable API ErrNotFound", err)
	}
	if errors.Is(err, contentdomain.ErrNotFound) {
		t.Fatalf("internal domain error leaked through Learning API: %v", err)
	}
}
