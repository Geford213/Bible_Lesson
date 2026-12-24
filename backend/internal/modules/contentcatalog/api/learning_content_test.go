package api

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/application"
	contentdomain "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/domain"
)

type learningContentReaderStub struct {
	course           contentdomain.Course
	lessons          []contentdomain.CourseLesson
	snapshotCourse   contentdomain.Course
	snapshotLessons  []contentdomain.Lesson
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

func (s *learningContentReaderStub) GetPublishedCourseRunSnapshot(
	_ context.Context,
	courseID int64,
) (contentdomain.Course, []contentdomain.Lesson, error) {
	s.requestedCourse = courseID
	return s.snapshotCourse, s.snapshotLessons, s.err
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

func TestLearningContentFacadeReturnsMetadataOnlyCourseRunSnapshot(t *testing.T) {
	reader := &learningContentReaderStub{
		snapshotCourse: contentdomain.Course{ID: 91, Title: "Published course"},
		snapshotLessons: []contentdomain.Lesson{
			{
				ID: 12, CourseID: 91, CourseTitle: "Published course",
				LessonVersionID: 34, VersionNumber: 2, Position: 1,
				Title: "First lesson", QuestionCount: 3,
			},
			{
				ID: 13, CourseID: 91, CourseTitle: "Published course",
				LessonVersionID: 35, VersionNumber: 4, Position: 2,
				Title: "Second lesson", QuestionCount: 5,
			},
		},
	}
	facade := NewLearningContent(application.NewLearningContentService(reader))
	snapshotReader, ok := facade.(CourseRunSnapshotReader)
	if !ok {
		t.Fatal("LearningContent facade does not expose CourseRunSnapshotReader")
	}
	got, err := snapshotReader.GetPublishedCourseRunSnapshot(context.Background(), 91)
	if err != nil {
		t.Fatalf("GetPublishedCourseRunSnapshot(): %v", err)
	}
	if reader.requestedCourse != 91 {
		t.Fatalf("requested course ID = %d, want 91", reader.requestedCourse)
	}
	if got.CourseID != 91 || got.CourseTitle != "Published course" || len(got.Lessons) != 2 {
		t.Fatalf("unexpected course snapshot: %+v", got)
	}
	if got.Lessons[0].LessonID != 12 || got.Lessons[0].LessonVersionID != 34 ||
		got.Lessons[0].VersionNumber != 2 || got.Lessons[0].Position != 1 ||
		got.Lessons[0].Title != "First lesson" || got.Lessons[0].QuestionCount != 3 ||
		got.Lessons[1].LessonID != 13 || got.Lessons[1].LessonVersionID != 35 ||
		got.Lessons[1].VersionNumber != 4 || got.Lessons[1].Position != 2 ||
		got.Lessons[1].Title != "Second lesson" || got.Lessons[1].QuestionCount != 5 {
		t.Fatalf("snapshot lesson mapping is incomplete: %+v", got.Lessons)
	}

	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("marshal course run snapshot: %v", err)
	}
	for _, forbiddenField := range []string{
		"expected_answer", "expected_explanation", "is_correct", "criteria",
		"common_mistakes", "bible_passages", "options", "note",
	} {
		if strings.Contains(string(encoded), forbiddenField) {
			t.Fatalf("course run snapshot exposed forbidden field %q: %s", forbiddenField, encoded)
		}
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
