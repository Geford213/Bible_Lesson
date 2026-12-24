package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/bibletext"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/docximport"
	legacy "github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/httpserver"
	contentcatalogapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/api"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/ports"
)

// contentCatalogHTTPAdapter is the transport anti-corruption layer. It depends
// only on the Content Catalog public API and maps its DTOs to stable legacy
// HTTP contracts; it does not import the module's application or domain.
type contentCatalogHTTPAdapter struct {
	catalog   contentcatalogapi.Catalog
	authoring contentcatalogapi.Authoring
}

func newContentCatalogHTTPAdapter(
	catalog contentcatalogapi.Catalog,
	authoring contentcatalogapi.Authoring,
) *contentCatalogHTTPAdapter {
	return &contentCatalogHTTPAdapter{catalog: catalog, authoring: authoring}
}

func (a *contentCatalogHTTPAdapter) ListCourses(ctx context.Context) ([]legacy.Course, error) {
	courses, err := a.catalog.ListCourses(ctx)
	if err != nil {
		return nil, mapContentCatalogApplicationError(err)
	}
	result := make([]legacy.Course, 0, len(courses))
	for _, course := range courses {
		result = append(result, legacyCourse(course))
	}
	return result, nil
}

func (a *contentCatalogHTTPAdapter) GetCourse(ctx context.Context, courseID int64) (legacy.Course, error) {
	course, err := a.catalog.GetCourse(ctx, courseID)
	if err != nil {
		return legacy.Course{}, mapContentCatalogApplicationError(err)
	}
	return legacyCourse(course), nil
}

func (a *contentCatalogHTTPAdapter) ListCourseLessons(ctx context.Context, courseID int64) ([]legacy.Lesson, error) {
	lessons, err := a.catalog.ListCourseLessons(ctx, courseID)
	if err != nil {
		return nil, mapContentCatalogApplicationError(err)
	}
	result := make([]legacy.Lesson, 0, len(lessons))
	for _, lesson := range lessons {
		result = append(result, legacyLesson(lesson))
	}
	return result, nil
}

func (a *contentCatalogHTTPAdapter) GetLessonDetail(ctx context.Context, lessonID int64) (legacy.LessonDetail, error) {
	detail, err := a.catalog.GetLessonDetail(ctx, lessonID)
	if err != nil {
		return legacy.LessonDetail{}, mapContentCatalogApplicationError(err)
	}
	return legacyLessonDetail(detail), nil
}

func (a *contentCatalogHTTPAdapter) GetLessonDetailInCourse(
	ctx context.Context,
	courseID, lessonID int64,
) (legacy.LessonDetail, error) {
	detail, err := a.catalog.GetLessonDetailInCourse(ctx, courseID, lessonID)
	if err != nil {
		return legacy.LessonDetail{}, mapContentCatalogApplicationError(err)
	}
	return legacyLessonDetail(detail), nil
}

func (a *contentCatalogHTTPAdapter) ListCourseCategories(ctx context.Context) ([]legacy.CourseCategory, error) {
	categories, err := a.catalog.ListCourseCategories(ctx)
	if err != nil {
		return nil, mapContentCatalogApplicationError(err)
	}
	result := make([]legacy.CourseCategory, 0, len(categories))
	for _, category := range categories {
		result = append(result, legacyCourseCategory(category))
	}
	return result, nil
}

func (a *contentCatalogHTTPAdapter) ListCoursesForStaff(ctx context.Context) ([]legacy.Course, error) {
	courses, err := a.authoring.ListCoursesForStaff(ctx)
	if err != nil {
		return nil, mapContentCatalogApplicationError(err)
	}
	result := make([]legacy.Course, 0, len(courses))
	for _, course := range courses {
		result = append(result, legacyCourse(course))
	}
	return result, nil
}

func (a *contentCatalogHTTPAdapter) ListLessonsForStaffByCourseID(
	ctx context.Context,
	courseID int64,
) ([]legacy.StaffLesson, error) {
	lessons, err := a.authoring.ListLessonsForStaffByCourseID(ctx, courseID)
	if err != nil {
		return nil, mapContentCatalogApplicationError(err)
	}
	result := make([]legacy.StaffLesson, 0, len(lessons))
	for _, lesson := range lessons {
		result = append(result, legacyStaffLesson(lesson))
	}
	return result, nil
}

func (a *contentCatalogHTTPAdapter) ListQuestionsForStaffVersion(
	ctx context.Context,
	versionID int64,
) ([]legacy.LessonQuestion, error) {
	questions, err := a.authoring.ListQuestionsForStaffVersion(ctx, versionID)
	if err != nil {
		return nil, mapContentCatalogApplicationError(err)
	}
	result := make([]legacy.LessonQuestion, 0, len(questions))
	for _, question := range questions {
		result = append(result, legacyCatalogLessonQuestion(question))
	}
	return result, nil
}

func (a *contentCatalogHTTPAdapter) ListCourseCategoriesForStaff(ctx context.Context) ([]legacy.CourseCategory, error) {
	categories, err := a.authoring.ListCourseCategoriesForStaff(ctx)
	if err != nil {
		return nil, mapContentCatalogApplicationError(err)
	}
	result := make([]legacy.CourseCategory, 0, len(categories))
	for _, category := range categories {
		result = append(result, legacyCourseCategory(category))
	}
	return result, nil
}

func (a *contentCatalogHTTPAdapter) CreateCourseCategory(
	ctx context.Context,
	title string,
	createdByStaffID int64,
) (legacy.CourseCategory, error) {
	category, err := a.authoring.CreateCourseCategory(ctx, title, createdByStaffID)
	if err != nil {
		return legacy.CourseCategory{}, mapContentCatalogApplicationError(err)
	}
	return legacyCourseCategory(category), nil
}

func (a *contentCatalogHTTPAdapter) CreateDraftCourse(
	ctx context.Context,
	params legacy.CreateCourseParams,
) (legacy.Course, error) {
	course, err := a.authoring.CreateDraftCourse(ctx, contentcatalogapi.CreateCourseCommand{
		CategoryID: params.CategoryID, Slug: params.Slug, Title: params.Title,
		Description: cloneLegacyString(params.Description), CreatedByStaffID: params.CreatedByStaffID,
	})
	if err != nil {
		return legacy.Course{}, mapContentCatalogApplicationError(err)
	}
	return legacyCourse(course), nil
}

func (a *contentCatalogHTTPAdapter) CreateDraftLesson(
	ctx context.Context,
	params legacy.CreateLessonParams,
) (legacy.Lesson, error) {
	lesson, err := a.authoring.CreateDraftLesson(ctx, contentcatalogapi.CreateLessonCommand{
		CourseID: params.CourseID, Title: params.Title,
		Description: cloneLegacyString(params.Description), CreatedByStaffID: params.CreatedByStaffID,
	})
	if err != nil {
		return legacy.Lesson{}, mapContentCatalogApplicationError(err)
	}
	return legacyLesson(lesson), nil
}

func (a *contentCatalogHTTPAdapter) UpdateDraftLessonVersion(
	ctx context.Context,
	versionID int64,
	title string,
	description *string,
	updatedByStaffID int64,
) error {
	return mapContentCatalogApplicationError(a.authoring.UpdateDraftLessonVersion(
		ctx, versionID, title, cloneLegacyString(description), updatedByStaffID,
	))
}

func (a *contentCatalogHTTPAdapter) CreateDraftRevision(
	ctx context.Context,
	lessonID, createdByStaffID int64,
) (legacy.Lesson, error) {
	lesson, err := a.authoring.CreateDraftRevision(ctx, lessonID, createdByStaffID)
	if err != nil {
		return legacy.Lesson{}, mapContentCatalogApplicationError(err)
	}
	return legacyLesson(lesson), nil
}

func (a *contentCatalogHTTPAdapter) ImportDraftLesson(
	ctx context.Context,
	params legacy.ImportDraftLessonParams,
) (legacy.Lesson, error) {
	lesson, err := a.authoring.ImportDraftLesson(ctx, contentImportDraftLesson(params))
	if err != nil {
		return legacy.Lesson{}, mapContentCatalogApplicationError(err)
	}
	return legacyLesson(lesson), nil
}

func (a *contentCatalogHTTPAdapter) CreateQuestion(
	ctx context.Context,
	params legacy.CreateQuestionParams,
) (legacy.LessonQuestion, error) {
	question, err := a.authoring.CreateQuestion(ctx, contentCreateQuestion(params))
	if err != nil {
		return legacy.LessonQuestion{}, mapContentCatalogApplicationError(err)
	}
	return legacyCatalogLessonQuestion(question), nil
}

func (a *contentCatalogHTTPAdapter) UpdateQuestion(
	ctx context.Context,
	questionID int64,
	params legacy.CreateQuestionParams,
	updatedByStaffID int64,
) (legacy.LessonQuestion, error) {
	question, err := a.authoring.UpdateQuestion(ctx, questionID, contentCreateQuestion(params), updatedByStaffID)
	if err != nil {
		return legacy.LessonQuestion{}, mapContentCatalogApplicationError(err)
	}
	return legacyCatalogLessonQuestion(question), nil
}

func (a *contentCatalogHTTPAdapter) PublishLessonVersion(ctx context.Context, versionID, staffID int64) error {
	return mapContentCatalogApplicationError(a.authoring.PublishLessonVersion(ctx, versionID, staffID))
}

func (a *contentCatalogHTTPAdapter) PublishCourse(ctx context.Context, courseID, staffID int64) error {
	return mapContentCatalogApplicationError(a.authoring.PublishCourse(ctx, courseID, staffID))
}

func (a *contentCatalogHTTPAdapter) ExtractLessonDocumentText(input io.Reader) (string, error) {
	text, err := a.authoring.ExtractLessonDocumentText(input)
	if err != nil {
		return "", mapDOCXApplicationError(err, false)
	}
	return text, nil
}

func (a *contentCatalogHTTPAdapter) ImportLessonDocument(
	ctx context.Context,
	courseID int64,
	input io.Reader,
	createdByStaffID int64,
) (legacy.Lesson, error) {
	lesson, err := a.authoring.ImportLessonDocument(ctx, courseID, input, createdByStaffID)
	if err != nil {
		return legacy.Lesson{}, mapDOCXApplicationError(err, true)
	}
	return legacyLesson(lesson), nil
}

func mapDOCXApplicationError(err error, importing bool) error {
	switch {
	case errors.Is(err, docximport.ErrTooLarge):
		return fmt.Errorf("%w: %w", httpserver.ErrDOCXUploadTooLarge, err)
	case errors.Is(err, docximport.ErrInvalidDOCX):
		return fmt.Errorf("%w: %w", httpserver.ErrInvalidDOCX, err)
	case importing && errors.Is(err, contentcatalogapi.ErrInvalidInput):
		return fmt.Errorf("%w: %w", httpserver.ErrInvalidLessonDocument, err)
	default:
		return mapContentCatalogApplicationError(err)
	}
}

func mapContentCatalogApplicationError(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, contentcatalogapi.ErrNotFound):
		return fmt.Errorf("%w: %w", legacy.ErrNotFound, err)
	case errors.Is(err, contentcatalogapi.ErrConflict):
		return fmt.Errorf("%w: %w", legacy.ErrConflict, err)
	case errors.Is(err, contentcatalogapi.ErrInvalidInput):
		return fmt.Errorf("%w: %w", legacy.ErrInvalidInput, err)
	case errors.Is(err, contentcatalogapi.ErrInvalidState):
		return fmt.Errorf("%w: %w", legacy.ErrInvalidState, err)
	default:
		return err
	}
}

func legacyCourse(source contentcatalogapi.Course) legacy.Course {
	return legacy.Course{
		ID: source.ID, CategoryID: source.CategoryID, CategoryTitle: source.CategoryTitle,
		Slug: source.Slug, Title: source.Title, Description: cloneLegacyString(source.Description),
		Status: source.Status, PublishedAt: cloneLegacyTime(source.PublishedAt),
		CreatedAt: source.CreatedAt, UpdatedAt: source.UpdatedAt, LessonCount: source.LessonCount,
	}
}

func legacyCourseCategory(source contentcatalogapi.CourseCategory) legacy.CourseCategory {
	return legacy.CourseCategory{
		ID: source.ID, Title: source.Title, SortOrder: source.SortOrder, CourseCount: source.CourseCount,
	}
}

func legacyLesson(source contentcatalogapi.Lesson) legacy.Lesson {
	return legacy.Lesson{
		ID: source.ID, CourseID: source.CourseID, CourseTitle: source.CourseTitle,
		Position: source.Position, LessonVersionID: source.LessonVersionID,
		VersionNumber: source.VersionNumber, Title: source.Title,
		Description: cloneLegacyString(source.Description), PublishedAt: cloneLegacyTime(source.PublishedAt),
		QuestionCount: source.QuestionCount,
	}
}

func legacyStaffLesson(source contentcatalogapi.StaffLesson) legacy.StaffLesson {
	return legacy.StaffLesson{
		ID: source.ID, CourseID: source.CourseID, CourseTitle: source.CourseTitle,
		Position: source.Position, LessonVersionID: source.LessonVersionID,
		VersionNumber: source.VersionNumber, VersionStatus: source.VersionStatus,
		Title: source.Title, Description: cloneLegacyString(source.Description),
		PublishedAt: cloneLegacyTime(source.PublishedAt), QuestionCount: source.QuestionCount,
	}
}

func legacyLessonDetail(source contentcatalogapi.LessonDetail) legacy.LessonDetail {
	result := legacy.LessonDetail{Lesson: legacyLesson(source.Lesson)}
	result.Questions = make([]legacy.LessonQuestion, 0, len(source.Questions))
	for _, question := range source.Questions {
		result.Questions = append(result.Questions, legacyLessonQuestion(question))
	}
	return result
}

func legacyLessonQuestion(source contentcatalogapi.LessonQuestion) legacy.LessonQuestion {
	result := legacy.LessonQuestion{
		ID: source.ID, LessonVersionID: source.LessonVersionID,
		QuestionNumber: source.QuestionNumber, Prompt: source.Prompt,
		AnswerType: source.AnswerType, CreatedAt: source.CreatedAt, UpdatedAt: source.UpdatedAt,
		Options: make([]legacy.QuestionOption, 0, len(source.Options)),
	}
	for _, option := range source.Options {
		result.Options = append(result.Options, legacy.QuestionOption{
			ID: option.ID, Key: option.Key, Text: option.Text,
		})
	}
	return result
}

func legacyCatalogLessonQuestion(source contentcatalogapi.StaffQuestion) legacy.LessonQuestion {
	result := legacy.LessonQuestion{
		ID: source.ID, LessonVersionID: source.LessonVersionID,
		QuestionNumber: source.QuestionNumber, Prompt: source.Prompt,
		ExpectedAnswer: source.ExpectedAnswer, AnswerType: source.AnswerType,
		ExpectedExplanation: cloneLegacyString(source.ExpectedExplanation),
		Note:                cloneLegacyString(source.Note), CreatedAt: source.CreatedAt, UpdatedAt: source.UpdatedAt,
		Options:        make([]legacy.QuestionOption, 0, len(source.Options)),
		Criteria:       make([]legacy.QuestionCriterion, 0, len(source.Criteria)),
		CommonMistakes: make([]legacy.CommonMistake, 0, len(source.CommonMistakes)),
		BiblePassages:  make([]legacy.BiblePassage, 0, len(source.BiblePassages)),
	}
	for _, option := range source.Options {
		result.Options = append(result.Options, legacy.QuestionOption{
			ID: option.ID, Key: option.Key, Text: option.Text, IsCorrect: option.IsCorrect,
		})
	}
	for _, criterion := range source.Criteria {
		result.Criteria = append(result.Criteria, legacy.QuestionCriterion{
			Key: criterion.Key, Description: criterion.Description,
			Weight: criterion.Weight, Required: criterion.Required,
		})
	}
	for _, mistake := range source.CommonMistakes {
		result.CommonMistakes = append(result.CommonMistakes, legacy.CommonMistake{
			Text: mistake.Text, Explanation: mistake.Explanation,
		})
	}
	for _, passage := range source.BiblePassages {
		result.BiblePassages = append(result.BiblePassages, legacy.BiblePassage{
			ID: passage.ID, BookName: passage.BookName, Chapter: passage.Chapter,
			StartVerse: passage.StartVerse, EndVerse: passage.EndVerse,
			TranslationName: cloneLegacyString(passage.TranslationName),
			PassageText:     cloneLegacyString(passage.PassageText),
			SourceNote:      cloneLegacyString(passage.SourceNote),
		})
	}
	return result
}

func contentImportDraftLesson(source legacy.ImportDraftLessonParams) contentcatalogapi.ImportDraftLessonCommand {
	result := contentcatalogapi.ImportDraftLessonCommand{
		CourseID: source.CourseID, Title: source.Title,
		Description: cloneLegacyString(source.Description), CreatedByStaffID: source.CreatedByStaffID,
		Questions: make([]contentcatalogapi.ImportDraftQuestionCommand, 0, len(source.Questions)),
	}
	for _, question := range source.Questions {
		item := contentcatalogapi.ImportDraftQuestionCommand{
			Number: question.Number, Prompt: question.Prompt, AnswerType: question.AnswerType,
			ExpectedAnswer:      question.ExpectedAnswer,
			ExpectedExplanation: cloneLegacyString(question.ExpectedExplanation),
			Note:                cloneLegacyString(question.Note),
			Options:             make([]contentcatalogapi.ImportDraftOptionInput, 0, len(question.Options)),
			BiblePassages:       make([]contentcatalogapi.BiblePassageInput, 0, len(question.BiblePassages)),
		}
		for _, option := range question.Options {
			item.Options = append(item.Options, contentcatalogapi.ImportDraftOptionInput{
				Text: option.Text, IsCorrect: option.IsCorrect,
			})
		}
		for _, passage := range question.BiblePassages {
			item.BiblePassages = append(item.BiblePassages, contentcatalogapi.BiblePassageInput{
				BookName: passage.BookName, Chapter: passage.Chapter,
				StartVerse: passage.StartVerse, EndVerse: passage.EndVerse,
				TranslationName: cloneLegacyString(passage.TranslationName),
				PassageText:     cloneLegacyString(passage.PassageText),
				SourceNote:      cloneLegacyString(passage.SourceNote),
			})
		}
		result.Questions = append(result.Questions, item)
	}
	return result
}

func contentCreateQuestion(source legacy.CreateQuestionParams) contentcatalogapi.CreateQuestionCommand {
	result := contentcatalogapi.CreateQuestionCommand{
		LessonVersionID: source.LessonVersionID, QuestionNumber: source.QuestionNumber,
		Prompt: source.Prompt, ExpectedAnswer: source.ExpectedAnswer, AnswerType: source.AnswerType,
		ExpectedExplanation: cloneLegacyString(source.ExpectedExplanation),
		Note:                cloneLegacyString(source.Note), CreatedByStaffID: source.CreatedByStaffID,
		Options:        make([]contentcatalogapi.QuestionOptionInput, 0, len(source.Options)),
		Criteria:       make([]contentcatalogapi.QuestionCriterionInput, 0, len(source.Criteria)),
		CommonMistakes: make([]contentcatalogapi.CommonMistake, 0, len(source.CommonMistakes)),
		BiblePassages:  make([]contentcatalogapi.BiblePassageInput, 0, len(source.BiblePassages)),
	}
	for _, option := range source.Options {
		result.Options = append(result.Options, contentcatalogapi.QuestionOptionInput{
			Key: option.Key, Text: option.Text, IsCorrect: option.IsCorrect,
		})
	}
	for _, criterion := range source.Criteria {
		result.Criteria = append(result.Criteria, contentcatalogapi.QuestionCriterionInput{
			Key: criterion.Key, Description: criterion.Description,
			Weight: criterion.Weight, Required: cloneLegacyBool(criterion.Required),
		})
	}
	for _, mistake := range source.CommonMistakes {
		result.CommonMistakes = append(result.CommonMistakes, contentcatalogapi.CommonMistake{
			Text: mistake.Text, Explanation: mistake.Explanation,
		})
	}
	for _, passage := range source.BiblePassages {
		result.BiblePassages = append(result.BiblePassages, contentcatalogapi.BiblePassageInput{
			BookName: passage.BookName, Chapter: passage.Chapter,
			StartVerse: passage.StartVerse, EndVerse: passage.EndVerse,
			TranslationName: cloneLegacyString(passage.TranslationName),
			PassageText:     cloneLegacyString(passage.PassageText),
			SourceNote:      cloneLegacyString(passage.SourceNote),
		})
	}
	return result
}

func cloneLegacyString(value *string) *string {
	if value == nil {
		return nil
	}
	cloned := *value
	return &cloned
}

func cloneLegacyBool(value *bool) *bool {
	if value == nil {
		return nil
	}
	cloned := *value
	return &cloned
}

func cloneLegacyTime(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	cloned := *value
	return &cloned
}

var (
	_ httpserver.CatalogAPI        = (*contentCatalogHTTPAdapter)(nil)
	_ httpserver.StaffAuthoringAPI = (*contentCatalogHTTPAdapter)(nil)
	_ interface {
		ListCourseCategoriesForStaff(context.Context) ([]legacy.CourseCategory, error)
		CreateCourseCategory(context.Context, string, int64) (legacy.CourseCategory, error)
		ExtractLessonDocumentText(io.Reader) (string, error)
		ImportLessonDocument(context.Context, int64, io.Reader, int64) (legacy.Lesson, error)
	} = (*contentCatalogHTTPAdapter)(nil)
	_ ports.BibleChapterReferenceResolver = (*bibleChapterReferenceResolver)(nil)
)

type bibleChapterReferenceResolver struct{}

func newBibleChapterReferenceResolver() bibleChapterReferenceResolver {
	return bibleChapterReferenceResolver{}
}

func (bibleChapterReferenceResolver) ResolveBibleChapter(
	bookName, translationName string,
) (ports.BibleChapterReference, bool) {
	if !bibletext.IsSynodalTranslation(translationName) {
		return ports.BibleChapterReference{}, false
	}
	bookID, ok := bibletext.BookID(bookName)
	if !ok {
		return ports.BibleChapterReference{}, false
	}
	return ports.BibleChapterReference{TranslationCode: "synodal", BookID: bookID}, true
}
