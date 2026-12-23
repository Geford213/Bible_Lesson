package application

import (
	"context"
	"errors"
	"testing"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/domain"
)

type authoringPortsStub struct {
	courses             []domain.Course
	lessons             []domain.StaffLesson
	questions           []domain.LessonQuestion
	categories          []domain.CourseCategory
	createdCourse       domain.CreateCourseParams
	createdLesson       domain.CreateLessonParams
	imported            domain.ImportDraftLessonParams
	createdQuestion     domain.CreateQuestionParams
	updatedQuestion     domain.CreateQuestionParams
	createdCategory     string
	publishedVersionID  int64
	publishedCourseID   int64
	courseCalls         int
	lessonCalls         int
	importCalls         int
	questionCalls       int
	updateQuestionCalls int
	publishLessonCalls  int
	publishCourseCalls  int
	err                 error
}

func (s *authoringPortsStub) ListCoursesForStaff(context.Context) ([]domain.Course, error) {
	return s.courses, s.err
}
func (s *authoringPortsStub) ListLessonsForStaffByCourseID(context.Context, int64) ([]domain.StaffLesson, error) {
	return s.lessons, s.err
}
func (s *authoringPortsStub) ListQuestionsForStaffVersion(context.Context, int64) ([]domain.LessonQuestion, error) {
	return s.questions, s.err
}
func (s *authoringPortsStub) ListCourseCategoriesForStaff(context.Context) ([]domain.CourseCategory, error) {
	return s.categories, s.err
}
func (s *authoringPortsStub) CreateCourseCategory(_ context.Context, title string, _ int64) (domain.CourseCategory, error) {
	s.createdCategory = title
	return domain.CourseCategory{Title: title}, s.err
}
func (s *authoringPortsStub) CreateDraftCourse(_ context.Context, params domain.CreateCourseParams) (domain.Course, error) {
	s.courseCalls++
	s.createdCourse = params
	return domain.Course{Title: params.Title, Slug: params.Slug}, s.err
}
func (s *authoringPortsStub) CreateDraftLesson(_ context.Context, params domain.CreateLessonParams) (domain.Lesson, error) {
	s.lessonCalls++
	s.createdLesson = params
	return domain.Lesson{Title: params.Title}, s.err
}
func (s *authoringPortsStub) UpdateDraftLessonVersion(context.Context, int64, string, *string, int64) error {
	return s.err
}
func (s *authoringPortsStub) CreateDraftRevision(context.Context, int64, int64) (domain.Lesson, error) {
	return domain.Lesson{}, s.err
}
func (s *authoringPortsStub) ImportDraftLesson(_ context.Context, params domain.ImportDraftLessonParams) (domain.Lesson, error) {
	s.importCalls++
	s.imported = params
	return domain.Lesson{Title: params.Title}, s.err
}
func (s *authoringPortsStub) CreateQuestionWithMaterials(_ context.Context, params domain.CreateQuestionParams) (domain.LessonQuestion, error) {
	s.questionCalls++
	s.createdQuestion = params
	return domain.LessonQuestion{Prompt: params.Prompt}, s.err
}
func (s *authoringPortsStub) UpdateQuestionWithMaterials(_ context.Context, _ int64, params domain.CreateQuestionParams, _ int64) (domain.LessonQuestion, error) {
	s.updateQuestionCalls++
	s.updatedQuestion = params
	return domain.LessonQuestion{Prompt: params.Prompt}, s.err
}
func (s *authoringPortsStub) PublishLessonVersion(_ context.Context, versionID, _ int64) error {
	s.publishLessonCalls++
	s.publishedVersionID = versionID
	return s.err
}
func (s *authoringPortsStub) PublishCourse(_ context.Context, courseID, _ int64) error {
	s.publishCourseCalls++
	s.publishedCourseID = courseID
	return s.err
}

func testAuthoringService(stub *authoringPortsStub) *AuthoringService {
	return NewAuthoringService(AuthoringDependencies{
		Catalog: stub, Categories: stub, Courses: stub, Lessons: stub,
		Questions: stub, Publication: stub,
	})
}

func TestAuthoringServiceNormalizesAndCreatesDraftCourse(t *testing.T) {
	stub := &authoringPortsStub{}
	service := testAuthoringService(stub)

	course, err := service.CreateDraftCourse(context.Background(), domain.CreateCourseParams{
		Slug: "  bible-study  ", Title: "  Новый курс  ", CreatedByStaffID: 12,
	})
	if err != nil {
		t.Fatalf("create course: %v", err)
	}
	if course.Title != "Новый курс" || stub.createdCourse.Slug != "bible-study" || stub.courseCalls != 1 {
		t.Fatalf("unexpected normalized course: course=%+v params=%+v calls=%d", course, stub.createdCourse, stub.courseCalls)
	}
}

func TestAuthoringServiceRejectsInvalidCourseBeforePersistence(t *testing.T) {
	stub := &authoringPortsStub{}
	_, err := testAuthoringService(stub).CreateDraftCourse(context.Background(), domain.CreateCourseParams{
		Slug: "bad--slug", Title: "Курс", CreatedByStaffID: 12,
	})
	if !errors.Is(err, domain.ErrInvalidContent) {
		t.Fatalf("error=%v, want ErrInvalidContent", err)
	}
	if stub.courseCalls != 0 {
		t.Fatalf("invalid course reached persistence: calls=%d", stub.courseCalls)
	}
}

func TestAuthoringServiceValidatesAndNormalizesImportedLesson(t *testing.T) {
	stub := &authoringPortsStub{}
	service := testAuthoringService(stub)
	explanation := " пояснение "
	description := " описание "
	lesson, err := service.ImportDraftLesson(context.Background(), domain.ImportDraftLessonParams{
		CourseID: 2, Title: " Урок ", Description: &description, CreatedByStaffID: 5,
		Questions: []domain.ImportDraftQuestionParams{{
			Number: 1, Prompt: " Вопрос? ", AnswerType: domain.AnswerTypeMultipleChoice,
			Options: []domain.ImportDraftOptionInput{
				{Text: " Первый ", IsCorrect: true},
				{Text: " Второй "},
			},
			ExpectedExplanation: &explanation,
		}},
	})
	if err != nil {
		t.Fatalf("import lesson: %v", err)
	}
	if lesson.Title != "Урок" || stub.importCalls != 1 ||
		stub.imported.Description == nil || *stub.imported.Description != "описание" ||
		stub.imported.Questions[0].Prompt != "Вопрос?" ||
		stub.imported.Questions[0].Options[0].Text != "Первый" ||
		*stub.imported.Questions[0].ExpectedExplanation != "пояснение" {
		t.Fatalf("import was not normalized before persistence: lesson=%+v imported=%+v", lesson, stub.imported)
	}
}

func TestAuthoringServiceRejectsImportWithoutCorrectChoice(t *testing.T) {
	stub := &authoringPortsStub{}
	_, err := testAuthoringService(stub).ImportDraftLesson(context.Background(), domain.ImportDraftLessonParams{
		CourseID: 2, Title: "Урок", CreatedByStaffID: 5,
		Questions: []domain.ImportDraftQuestionParams{{
			Number: 1, Prompt: "Выберите ответ", AnswerType: domain.AnswerTypeMultipleChoice,
			Options: []domain.ImportDraftOptionInput{{Text: "A"}, {Text: "B"}},
		}},
	})
	if !errors.Is(err, domain.ErrInvalidContent) {
		t.Fatalf("error=%v, want ErrInvalidContent", err)
	}
	if stub.importCalls != 0 {
		t.Fatalf("invalid lesson reached persistence: calls=%d", stub.importCalls)
	}
}

func TestAuthoringServiceValidatesQuestionsBeforeCallingWriter(t *testing.T) {
	stub := &authoringPortsStub{}
	_, err := testAuthoringService(stub).CreateQuestion(context.Background(), domain.CreateQuestionParams{
		LessonVersionID: 4, QuestionNumber: 1, Prompt: "Вопрос?",
		AnswerType: domain.AnswerTypeSingleChoice,
		Options:    []domain.QuestionOptionInput{{Key: "A", Text: "A"}, {Key: "B", Text: "B"}},
	})
	if !errors.Is(err, domain.ErrInvalidContent) {
		t.Fatalf("error=%v, want ErrInvalidContent", err)
	}
	if stub.questionCalls != 0 {
		t.Fatalf("invalid question reached persistence: calls=%d", stub.questionCalls)
	}
}

func TestAuthoringServiceDelegatesValidQuestionAfterNormalization(t *testing.T) {
	stub := &authoringPortsStub{}
	_, err := testAuthoringService(stub).CreateQuestion(context.Background(), domain.CreateQuestionParams{
		LessonVersionID: 4, QuestionNumber: 1, Prompt: " Вопрос? ",
		ExpectedAnswer: " Ответ ", AnswerType: domain.AnswerTypeText,
	})
	if err != nil {
		t.Fatalf("create question: %v", err)
	}
	if stub.questionCalls != 1 || stub.createdQuestion.Prompt != "Вопрос?" ||
		stub.createdQuestion.ExpectedAnswer != "Ответ" {
		t.Fatalf("question was not normalized before persistence: %+v", stub.createdQuestion)
	}
}

func TestAuthoringServicePublishesOnlyValidIdentifiers(t *testing.T) {
	stub := &authoringPortsStub{}
	service := testAuthoringService(stub)

	if err := service.PublishLessonVersion(context.Background(), 9, 3); err != nil {
		t.Fatalf("publish lesson version: %v", err)
	}
	if err := service.PublishCourse(context.Background(), 11, 3); err != nil {
		t.Fatalf("publish course: %v", err)
	}
	if stub.publishLessonCalls != 1 || stub.publishedVersionID != 9 ||
		stub.publishCourseCalls != 1 || stub.publishedCourseID != 11 {
		t.Fatalf("publication commands not delegated: %+v", stub)
	}
	if err := service.PublishCourse(context.Background(), 0, 3); !errors.Is(err, domain.ErrInvalidContent) {
		t.Fatalf("invalid course ID error=%v", err)
	}
	if stub.publishCourseCalls != 1 {
		t.Fatalf("invalid publication reached persistence: calls=%d", stub.publishCourseCalls)
	}
}
