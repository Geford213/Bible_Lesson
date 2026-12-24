package api

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/application"
	contentdomain "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/domain"
)

type catalogReaderStub struct {
	course contentdomain.Course
	lesson contentdomain.Lesson
	detail contentdomain.LessonDetail
	err    error
}

func (s catalogReaderStub) ListPublishedCourseCategories(context.Context) ([]contentdomain.CourseCategory, error) {
	return nil, s.err
}

func (s catalogReaderStub) ListPublishedCourses(context.Context) ([]contentdomain.Course, error) {
	if s.err != nil {
		return nil, s.err
	}
	return []contentdomain.Course{s.course}, nil
}

func (s catalogReaderStub) GetPublishedCourseByID(context.Context, int64) (contentdomain.Course, error) {
	return s.course, s.err
}

func (s catalogReaderStub) ListPublishedLessonsByCourseID(context.Context, int64) ([]contentdomain.Lesson, error) {
	if s.err != nil {
		return nil, s.err
	}
	return []contentdomain.Lesson{s.lesson}, nil
}

func (s catalogReaderStub) GetPublishedLessonByID(context.Context, int64) (contentdomain.Lesson, error) {
	return s.lesson, s.err
}

func (s catalogReaderStub) GetPublishedLessonInCourse(context.Context, int64, int64) (contentdomain.Lesson, error) {
	return s.lesson, s.err
}

func (s catalogReaderStub) ListQuestionsForVersion(context.Context, int64) ([]contentdomain.LessonQuestion, error) {
	return s.detail.Questions, s.err
}

type staffCatalogReaderStub struct {
	question contentdomain.LessonQuestion
	err      error
}

func (s staffCatalogReaderStub) ListCoursesForStaff(context.Context) ([]contentdomain.Course, error) {
	return nil, s.err
}

func (s staffCatalogReaderStub) ListLessonsForStaffByCourseID(context.Context, int64) ([]contentdomain.StaffLesson, error) {
	return nil, s.err
}

func (s staffCatalogReaderStub) ListQuestionsForStaffVersion(context.Context, int64) ([]contentdomain.LessonQuestion, error) {
	if s.err != nil {
		return nil, s.err
	}
	return []contentdomain.LessonQuestion{s.question}, nil
}

func (s staffCatalogReaderStub) ListCourseCategoriesForStaff(context.Context) ([]contentdomain.CourseCategory, error) {
	return nil, s.err
}

func TestCatalogFacadeReturnsLearnerSafeDTO(t *testing.T) {
	explanation := "internal explanation"
	note := "private note"
	passageText := "source passage"
	reader := catalogReaderStub{
		lesson: contentdomain.Lesson{ID: 10, Title: "Published lesson"},
		detail: contentdomain.LessonDetail{
			Lesson: contentdomain.Lesson{ID: 10, Title: "Published lesson"},
			Questions: []contentdomain.LessonQuestion{{
				ID: 20, LessonVersionID: 30, QuestionNumber: 1, Prompt: "Question?",
				ExpectedAnswer: "secret expected answer", AnswerType: contentdomain.AnswerTypeSingleChoice,
				ExpectedExplanation: &explanation, Note: &note,
				Criteria:       []contentdomain.QuestionCriterion{{Key: "meaning", Description: "private criterion", Weight: 1, Required: true}},
				CommonMistakes: []contentdomain.CommonMistake{{Text: "wrong", Explanation: "private mistake"}},
				BiblePassages:  []contentdomain.BiblePassage{{BookName: "Genesis", PassageText: &passageText}},
				Options:        []contentdomain.QuestionOption{{ID: 40, Key: "A", Text: "Choice", IsCorrect: true}},
			}},
		},
	}
	facade := NewCatalog(application.NewCatalogService(reader))
	got, err := facade.GetLessonDetail(context.Background(), 10)
	if err != nil {
		t.Fatalf("GetLessonDetail(): %v", err)
	}
	if len(got.Questions) != 1 || got.Questions[0].Prompt != "Question?" ||
		len(got.Questions[0].Options) != 1 || got.Questions[0].Options[0].IsCorrect {
		t.Fatalf("unexpected learner projection: %+v", got)
	}
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("marshal learner DTO: %v", err)
	}
	for _, secret := range []string{"secret expected answer", "internal explanation", "private note", "private criterion", "private mistake", "source passage", "is_correct"} {
		if strings.Contains(string(encoded), secret) {
			t.Fatalf("learner API DTO leaked %q: %s", secret, encoded)
		}
	}
}

func TestCatalogFacadeMapsInternalErrorsToStableAPIErrors(t *testing.T) {
	tests := []struct {
		name string
		from error
		want error
	}{
		{name: "not found", from: contentdomain.ErrNotFound, want: ErrNotFound},
		{name: "invalid input", from: contentdomain.ErrInvalidContent, want: ErrInvalidInput},
		{name: "conflict", from: contentdomain.ErrConflict, want: ErrConflict},
		{name: "invalid state", from: contentdomain.ErrInvalidState, want: ErrInvalidState},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			facade := NewCatalog(application.NewCatalogService(catalogReaderStub{err: test.from}))
			_, err := facade.ListCourses(context.Background())
			if !errors.Is(err, test.want) {
				t.Fatalf("error = %v, want errors.Is(_, %v)", err, test.want)
			}
			if errors.Is(err, test.from) {
				t.Fatalf("internal domain error leaked through API: %v", err)
			}
		})
	}
}

func TestAuthoringFacadeMapsStaffProjection(t *testing.T) {
	explanation := "expected explanation"
	note := "author note"
	translation := "Synodal"
	reader := staffCatalogReaderStub{
		question: contentdomain.LessonQuestion{
			ID: 8, LessonVersionID: 9, QuestionNumber: 2, Prompt: "What?",
			ExpectedAnswer: "expected", ExpectedExplanation: &explanation, Note: &note,
			AnswerType:     contentdomain.AnswerTypeMultipleChoice,
			Options:        []contentdomain.QuestionOption{{ID: 11, Key: "A", Text: "Yes", IsCorrect: true}},
			Criteria:       []contentdomain.QuestionCriterion{{Key: "meaning", Description: "Meaning", Weight: 1, Required: true}},
			CommonMistakes: []contentdomain.CommonMistake{{Text: "mistake", Explanation: "why"}},
			BiblePassages: []contentdomain.BiblePassage{{
				ID: 12, BookName: "John", Chapter: 17, StartVerse: 17, EndVerse: 17,
				TranslationName: &translation, PassageText: &explanation, SourceNote: &note,
			}},
		},
	}
	service := application.NewAuthoringService(application.AuthoringDependencies{Catalog: reader})
	facade := NewAuthoring(service)
	got, err := facade.ListQuestionsForStaffVersion(context.Background(), 9)
	if err != nil {
		t.Fatalf("ListQuestionsForStaffVersion(): %v", err)
	}
	if len(got) != 1 || got[0].ExpectedAnswer != "expected" ||
		got[0].ExpectedExplanation == nil || *got[0].ExpectedExplanation != explanation ||
		got[0].Note == nil || *got[0].Note != note ||
		len(got[0].Criteria) != 1 || got[0].Criteria[0].Key != "meaning" ||
		len(got[0].CommonMistakes) != 1 || len(got[0].BiblePassages) != 1 ||
		got[0].BiblePassages[0].SourceNote == nil || *got[0].BiblePassages[0].SourceNote != note ||
		len(got[0].Options) != 1 || !got[0].Options[0].IsCorrect {
		t.Fatalf("staff projection lost authoring data: %+v", got)
	}
}

func TestCreateQuestionCommandMapsAllAuthoringInputs(t *testing.T) {
	required := true
	explanation := "explanation"
	translation := "Synodal"
	command := CreateQuestionCommand{
		LessonVersionID: 77, QuestionNumber: 3, Prompt: "Question",
		ExpectedAnswer: "Answer", AnswerType: contentdomain.AnswerTypeText,
		ExpectedExplanation: &explanation, Note: &explanation, CreatedByStaffID: 19,
		Criteria: []QuestionCriterionInput{{
			Key: "meaning", Description: "Meaning", Weight: 2, Required: &required,
		}},
		Options:        []QuestionOptionInput{{Key: "A", Text: "Choice", IsCorrect: true}},
		CommonMistakes: []CommonMistake{{Text: "Wrong", Explanation: "Why"}},
		BiblePassages: []BiblePassageInput{{
			BookName: "John", Chapter: 17, StartVerse: 17, EndVerse: 17,
			TranslationName: &translation,
		}},
	}
	got := createQuestionParams(command)
	if got.LessonVersionID != 77 || got.CreatedByStaffID != 19 ||
		len(got.Criteria) != 1 || got.Criteria[0].Required == nil || !*got.Criteria[0].Required ||
		len(got.Options) != 1 || !got.Options[0].IsCorrect ||
		len(got.CommonMistakes) != 1 || len(got.BiblePassages) != 1 ||
		got.BiblePassages[0].TranslationName == nil || *got.BiblePassages[0].TranslationName != translation {
		t.Fatalf("command mapping lost data: %+v", got)
	}
	if got.ExpectedExplanation == command.ExpectedExplanation || got.Note == command.Note ||
		got.Criteria[0].Required == command.Criteria[0].Required ||
		got.BiblePassages[0].TranslationName == command.BiblePassages[0].TranslationName {
		t.Fatal("command mapping must clone pointer inputs")
	}
}

func TestImportDraftLessonCommandMapsNestedContent(t *testing.T) {
	translation := "Synodal"
	passageText := "Passage"
	command := ImportDraftLessonCommand{
		CourseID: 12, Title: "Imported lesson", CreatedByStaffID: 19,
		Questions: []ImportDraftQuestionCommand{{
			Number: 1, Prompt: "Question", AnswerType: contentdomain.AnswerTypeText,
			ExpectedAnswer: "Answer", Options: []ImportDraftOptionInput{{Text: "Option", IsCorrect: true}},
			BiblePassages: []BiblePassageInput{{
				BookName: "John", Chapter: 1, StartVerse: 1, EndVerse: 2,
				TranslationName: &translation, PassageText: &passageText,
			}},
		}},
	}
	got := importDraftLessonParams(command)
	if got.CourseID != 12 || len(got.Questions) != 1 ||
		len(got.Questions[0].Options) != 1 || !got.Questions[0].Options[0].IsCorrect ||
		len(got.Questions[0].BiblePassages) != 1 ||
		got.Questions[0].BiblePassages[0].PassageText == nil ||
		*got.Questions[0].BiblePassages[0].PassageText != passageText {
		t.Fatalf("import command mapping lost nested content: %+v", got)
	}
}

func TestNewCatalogAndAuthoringRejectNilServices(t *testing.T) {
	if NewCatalog(nil) != nil {
		t.Fatal("NewCatalog(nil) must return nil")
	}
	if NewAuthoring(nil) != nil {
		t.Fatal("NewAuthoring(nil) must return nil")
	}
}
