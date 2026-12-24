package api

import (
	"context"
	"io"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/application"
	contentdomain "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/domain"
)

// Authoring is the stable staff-facing contract for catalog management.
// Authentication and staff authorization remain the responsibility of the
// inbound adapter; this interface only exposes module-owned commands and DTOs.
type Authoring interface {
	ListCoursesForStaff(context.Context) ([]Course, error)
	ListLessonsForStaffByCourseID(context.Context, int64) ([]StaffLesson, error)
	ListQuestionsForStaffVersion(context.Context, int64) ([]StaffQuestion, error)
	ListCourseCategoriesForStaff(context.Context) ([]CourseCategory, error)
	CreateCourseCategory(context.Context, string, int64) (CourseCategory, error)
	CreateDraftCourse(context.Context, CreateCourseCommand) (Course, error)
	CreateDraftLesson(context.Context, CreateLessonCommand) (Lesson, error)
	UpdateDraftLessonVersion(context.Context, int64, string, *string, int64) error
	CreateDraftRevision(context.Context, int64, int64) (Lesson, error)
	ImportDraftLesson(context.Context, ImportDraftLessonCommand) (Lesson, error)
	CreateQuestion(context.Context, CreateQuestionCommand) (StaffQuestion, error)
	UpdateQuestion(context.Context, int64, CreateQuestionCommand, int64) (StaffQuestion, error)
	PublishLessonVersion(context.Context, int64, int64) error
	PublishCourse(context.Context, int64, int64) error
	ExtractLessonDocumentText(io.Reader) (string, error)
	ImportLessonDocument(context.Context, int64, io.Reader, int64) (Lesson, error)
}

type authoringFacade struct {
	service *application.AuthoringService
}

// NewAuthoring adapts staff authoring use cases to the public module contract.
func NewAuthoring(service *application.AuthoringService) Authoring {
	if service == nil {
		return nil
	}
	return &authoringFacade{service: service}
}

func (f *authoringFacade) ListCoursesForStaff(ctx context.Context) ([]Course, error) {
	if f == nil || f.service == nil {
		return nil, ErrInvalidState
	}
	values, err := f.service.ListCoursesForStaff(ctx)
	if err != nil {
		return nil, mapError(err)
	}
	result := make([]Course, 0, len(values))
	for _, value := range values {
		result = append(result, mapCourse(value))
	}
	return result, nil
}

func (f *authoringFacade) ListLessonsForStaffByCourseID(ctx context.Context, courseID int64) ([]StaffLesson, error) {
	if f == nil || f.service == nil {
		return nil, ErrInvalidState
	}
	values, err := f.service.ListLessonsForStaffByCourseID(ctx, courseID)
	if err != nil {
		return nil, mapError(err)
	}
	result := make([]StaffLesson, 0, len(values))
	for _, value := range values {
		result = append(result, mapStaffLesson(value))
	}
	return result, nil
}

func (f *authoringFacade) ListQuestionsForStaffVersion(ctx context.Context, versionID int64) ([]StaffQuestion, error) {
	if f == nil || f.service == nil {
		return nil, ErrInvalidState
	}
	values, err := f.service.ListQuestionsForStaffVersion(ctx, versionID)
	if err != nil {
		return nil, mapError(err)
	}
	result := make([]StaffQuestion, 0, len(values))
	for _, value := range values {
		result = append(result, mapStaffQuestion(value))
	}
	return result, nil
}

func (f *authoringFacade) ListCourseCategoriesForStaff(ctx context.Context) ([]CourseCategory, error) {
	if f == nil || f.service == nil {
		return nil, ErrInvalidState
	}
	values, err := f.service.ListCourseCategoriesForStaff(ctx)
	if err != nil {
		return nil, mapError(err)
	}
	result := make([]CourseCategory, 0, len(values))
	for _, value := range values {
		result = append(result, mapCourseCategory(value))
	}
	return result, nil
}

func (f *authoringFacade) CreateCourseCategory(
	ctx context.Context,
	title string,
	createdByStaffID int64,
) (CourseCategory, error) {
	if f == nil || f.service == nil {
		return CourseCategory{}, ErrInvalidState
	}
	value, err := f.service.CreateCourseCategory(ctx, title, createdByStaffID)
	if err != nil {
		return CourseCategory{}, mapError(err)
	}
	return mapCourseCategory(value), nil
}

func (f *authoringFacade) CreateDraftCourse(ctx context.Context, command CreateCourseCommand) (Course, error) {
	if f == nil || f.service == nil {
		return Course{}, ErrInvalidState
	}
	value, err := f.service.CreateDraftCourse(ctx, contentdomain.CreateCourseParams{
		CategoryID: command.CategoryID, Slug: command.Slug, Title: command.Title,
		Description: cloneString(command.Description), CreatedByStaffID: command.CreatedByStaffID,
	})
	if err != nil {
		return Course{}, mapError(err)
	}
	return mapCourse(value), nil
}

func (f *authoringFacade) CreateDraftLesson(ctx context.Context, command CreateLessonCommand) (Lesson, error) {
	if f == nil || f.service == nil {
		return Lesson{}, ErrInvalidState
	}
	value, err := f.service.CreateDraftLesson(ctx, contentdomain.CreateLessonParams{
		CourseID: command.CourseID, Title: command.Title,
		Description: cloneString(command.Description), CreatedByStaffID: command.CreatedByStaffID,
	})
	if err != nil {
		return Lesson{}, mapError(err)
	}
	return mapLesson(value), nil
}

func (f *authoringFacade) UpdateDraftLessonVersion(
	ctx context.Context,
	versionID int64,
	title string,
	description *string,
	updatedByStaffID int64,
) error {
	if f == nil || f.service == nil {
		return ErrInvalidState
	}
	return mapError(f.service.UpdateDraftLessonVersion(
		ctx, versionID, title, cloneString(description), updatedByStaffID,
	))
}

func (f *authoringFacade) CreateDraftRevision(ctx context.Context, lessonID, createdByStaffID int64) (Lesson, error) {
	if f == nil || f.service == nil {
		return Lesson{}, ErrInvalidState
	}
	value, err := f.service.CreateDraftRevision(ctx, lessonID, createdByStaffID)
	if err != nil {
		return Lesson{}, mapError(err)
	}
	return mapLesson(value), nil
}

func (f *authoringFacade) ImportDraftLesson(
	ctx context.Context,
	command ImportDraftLessonCommand,
) (Lesson, error) {
	if f == nil || f.service == nil {
		return Lesson{}, ErrInvalidState
	}
	value, err := f.service.ImportDraftLesson(ctx, importDraftLessonParams(command))
	if err != nil {
		return Lesson{}, mapError(err)
	}
	return mapLesson(value), nil
}

func (f *authoringFacade) CreateQuestion(ctx context.Context, command CreateQuestionCommand) (StaffQuestion, error) {
	if f == nil || f.service == nil {
		return StaffQuestion{}, ErrInvalidState
	}
	value, err := f.service.CreateQuestion(ctx, createQuestionParams(command))
	if err != nil {
		return StaffQuestion{}, mapError(err)
	}
	return mapStaffQuestion(value), nil
}

func (f *authoringFacade) UpdateQuestion(
	ctx context.Context,
	questionID int64,
	command CreateQuestionCommand,
	updatedByStaffID int64,
) (StaffQuestion, error) {
	if f == nil || f.service == nil {
		return StaffQuestion{}, ErrInvalidState
	}
	value, err := f.service.UpdateQuestion(ctx, questionID, createQuestionParams(command), updatedByStaffID)
	if err != nil {
		return StaffQuestion{}, mapError(err)
	}
	return mapStaffQuestion(value), nil
}

func (f *authoringFacade) PublishLessonVersion(ctx context.Context, versionID, staffID int64) error {
	if f == nil || f.service == nil {
		return ErrInvalidState
	}
	return mapError(f.service.PublishLessonVersion(ctx, versionID, staffID))
}

func (f *authoringFacade) PublishCourse(ctx context.Context, courseID, staffID int64) error {
	if f == nil || f.service == nil {
		return ErrInvalidState
	}
	return mapError(f.service.PublishCourse(ctx, courseID, staffID))
}

func (f *authoringFacade) ExtractLessonDocumentText(input io.Reader) (string, error) {
	if f == nil || f.service == nil {
		return "", ErrInvalidState
	}
	value, err := f.service.ExtractLessonDocumentText(input)
	if err != nil {
		return "", mapError(err)
	}
	return value, nil
}

func (f *authoringFacade) ImportLessonDocument(
	ctx context.Context,
	courseID int64,
	input io.Reader,
	createdByStaffID int64,
) (Lesson, error) {
	if f == nil || f.service == nil {
		return Lesson{}, ErrInvalidState
	}
	value, err := f.service.ImportLessonDocument(ctx, courseID, input, createdByStaffID)
	if err != nil {
		return Lesson{}, mapError(err)
	}
	return mapLesson(value), nil
}

func createQuestionParams(command CreateQuestionCommand) contentdomain.CreateQuestionParams {
	result := contentdomain.CreateQuestionParams{
		LessonVersionID: command.LessonVersionID, QuestionNumber: command.QuestionNumber,
		Prompt: command.Prompt, ExpectedAnswer: command.ExpectedAnswer, AnswerType: command.AnswerType,
		ExpectedExplanation: cloneString(command.ExpectedExplanation), Note: cloneString(command.Note),
		CreatedByStaffID: command.CreatedByStaffID,
		Criteria:         make([]contentdomain.QuestionCriterionInput, 0, len(command.Criteria)),
		Options:          make([]contentdomain.QuestionOptionInput, 0, len(command.Options)),
		CommonMistakes:   make([]contentdomain.CommonMistake, 0, len(command.CommonMistakes)),
		BiblePassages:    make([]contentdomain.BiblePassageInput, 0, len(command.BiblePassages)),
	}
	for _, criterion := range command.Criteria {
		result.Criteria = append(result.Criteria, contentdomain.QuestionCriterionInput{
			Key: criterion.Key, Description: criterion.Description,
			Weight: criterion.Weight, Required: cloneBool(criterion.Required),
		})
	}
	for _, option := range command.Options {
		result.Options = append(result.Options, contentdomain.QuestionOptionInput{
			Key: option.Key, Text: option.Text, IsCorrect: option.IsCorrect,
		})
	}
	for _, mistake := range command.CommonMistakes {
		result.CommonMistakes = append(result.CommonMistakes, contentdomain.CommonMistake{
			Text: mistake.Text, Explanation: mistake.Explanation,
		})
	}
	for _, passage := range command.BiblePassages {
		result.BiblePassages = append(result.BiblePassages, contentdomain.BiblePassageInput{
			BookName: passage.BookName, Chapter: passage.Chapter,
			StartVerse: passage.StartVerse, EndVerse: passage.EndVerse,
			TranslationName: cloneString(passage.TranslationName),
			PassageText:     cloneString(passage.PassageText), SourceNote: cloneString(passage.SourceNote),
		})
	}
	return result
}

func importDraftLessonParams(command ImportDraftLessonCommand) contentdomain.ImportDraftLessonParams {
	result := contentdomain.ImportDraftLessonParams{
		CourseID: command.CourseID, Title: command.Title,
		Description: cloneString(command.Description), CreatedByStaffID: command.CreatedByStaffID,
		Questions: make([]contentdomain.ImportDraftQuestionParams, 0, len(command.Questions)),
	}
	for _, question := range command.Questions {
		item := contentdomain.ImportDraftQuestionParams{
			Number: question.Number, Prompt: question.Prompt, AnswerType: question.AnswerType,
			ExpectedAnswer:      question.ExpectedAnswer,
			ExpectedExplanation: cloneString(question.ExpectedExplanation),
			Note:                cloneString(question.Note),
			Options:             make([]contentdomain.ImportDraftOptionInput, 0, len(question.Options)),
			BiblePassages:       make([]contentdomain.BiblePassageInput, 0, len(question.BiblePassages)),
		}
		for _, option := range question.Options {
			item.Options = append(item.Options, contentdomain.ImportDraftOptionInput{
				Text: option.Text, IsCorrect: option.IsCorrect,
			})
		}
		for _, passage := range question.BiblePassages {
			item.BiblePassages = append(item.BiblePassages, contentdomain.BiblePassageInput{
				BookName: passage.BookName, Chapter: passage.Chapter,
				StartVerse: passage.StartVerse, EndVerse: passage.EndVerse,
				TranslationName: cloneString(passage.TranslationName),
				PassageText:     cloneString(passage.PassageText), SourceNote: cloneString(passage.SourceNote),
			})
		}
		result.Questions = append(result.Questions, item)
	}
	return result
}

var _ Authoring = (*authoringFacade)(nil)
