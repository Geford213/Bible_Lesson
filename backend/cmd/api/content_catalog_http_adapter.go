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
	contentdomain "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/ports"
)

// contentCatalogCatalogUseCases is the learner-facing application contract
// adapted to the stable legacy HTTP/Mini App DTOs at the Composition Root.
type contentCatalogCatalogUseCases interface {
	ListCourses(context.Context) ([]contentdomain.Course, error)
	GetCourse(context.Context, int64) (contentdomain.Course, error)
	ListCourseLessons(context.Context, int64) ([]contentdomain.Lesson, error)
	GetLessonDetail(context.Context, int64) (contentdomain.LessonDetail, error)
	GetLessonDetailInCourse(context.Context, int64, int64) (contentdomain.LessonDetail, error)
	ListCourseCategories(context.Context) ([]contentdomain.CourseCategory, error)
}

// contentCatalogAuthoringUseCases is the staff authoring contract consumed by
// the existing protected HTTP endpoints. Authorization remains in httpserver.
type contentCatalogAuthoringUseCases interface {
	ListCoursesForStaff(context.Context) ([]contentdomain.Course, error)
	ListLessonsForStaffByCourseID(context.Context, int64) ([]contentdomain.StaffLesson, error)
	ListQuestionsForStaffVersion(context.Context, int64) ([]contentdomain.LessonQuestion, error)
	ListCourseCategoriesForStaff(context.Context) ([]contentdomain.CourseCategory, error)
	CreateCourseCategory(context.Context, string, int64) (contentdomain.CourseCategory, error)
	CreateDraftCourse(context.Context, contentdomain.CreateCourseParams) (contentdomain.Course, error)
	CreateDraftLesson(context.Context, contentdomain.CreateLessonParams) (contentdomain.Lesson, error)
	UpdateDraftLessonVersion(context.Context, int64, string, *string, int64) error
	CreateDraftRevision(context.Context, int64, int64) (contentdomain.Lesson, error)
	ImportDraftLesson(context.Context, contentdomain.ImportDraftLessonParams) (contentdomain.Lesson, error)
	CreateQuestion(context.Context, contentdomain.CreateQuestionParams) (contentdomain.LessonQuestion, error)
	UpdateQuestion(context.Context, int64, contentdomain.CreateQuestionParams, int64) (contentdomain.LessonQuestion, error)
	PublishLessonVersion(context.Context, int64, int64) error
	PublishCourse(context.Context, int64, int64) error
	ExtractLessonDocumentText(io.Reader) (string, error)
	ImportLessonDocument(context.Context, int64, io.Reader, int64) (contentdomain.Lesson, error)
}

// contentCatalogHTTPAdapter is an anti-corruption layer. No transport package
// imports Content & Catalog Domain/Application directly; legacy DTOs and JSON
// serialization remain unchanged while all business operations use new Use Cases.
type contentCatalogHTTPAdapter struct {
	catalog   contentCatalogCatalogUseCases
	authoring contentCatalogAuthoringUseCases
}

func newContentCatalogHTTPAdapter(
	catalog contentCatalogCatalogUseCases,
	authoring contentCatalogAuthoringUseCases,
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
	course, err := a.authoring.CreateDraftCourse(ctx, contentdomain.CreateCourseParams{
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
	lesson, err := a.authoring.CreateDraftLesson(ctx, contentdomain.CreateLessonParams{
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
	case importing && errors.Is(err, contentdomain.ErrInvalidContent):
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
	case errors.Is(err, contentdomain.ErrNotFound):
		return fmt.Errorf("%w: %w", legacy.ErrNotFound, err)
	case errors.Is(err, contentdomain.ErrConflict):
		return fmt.Errorf("%w: %w", legacy.ErrConflict, err)
	case errors.Is(err, contentdomain.ErrInvalidContent):
		return fmt.Errorf("%w: %w", legacy.ErrInvalidInput, err)
	case errors.Is(err, contentdomain.ErrInvalidState):
		return fmt.Errorf("%w: %w", legacy.ErrInvalidState, err)
	default:
		return err
	}
}

func legacyCourse(source contentdomain.Course) legacy.Course {
	return legacy.Course{
		ID: source.ID, CategoryID: source.CategoryID, CategoryTitle: source.CategoryTitle,
		Slug: source.Slug, Title: source.Title, Description: cloneLegacyString(source.Description),
		Status: source.Status, PublishedAt: cloneLegacyTime(source.PublishedAt),
		CreatedAt: source.CreatedAt, UpdatedAt: source.UpdatedAt, LessonCount: source.LessonCount,
	}
}

func legacyCourseCategory(source contentdomain.CourseCategory) legacy.CourseCategory {
	return legacy.CourseCategory{
		ID: source.ID, Title: source.Title, SortOrder: source.SortOrder, CourseCount: source.CourseCount,
	}
}

func legacyLesson(source contentdomain.Lesson) legacy.Lesson {
	return legacy.Lesson{
		ID: source.ID, CourseID: source.CourseID, CourseTitle: source.CourseTitle,
		Position: source.Position, LessonVersionID: source.LessonVersionID,
		VersionNumber: source.VersionNumber, Title: source.Title,
		Description: cloneLegacyString(source.Description), PublishedAt: cloneLegacyTime(source.PublishedAt),
		QuestionCount: source.QuestionCount,
	}
}

func legacyStaffLesson(source contentdomain.StaffLesson) legacy.StaffLesson {
	return legacy.StaffLesson{
		ID: source.ID, CourseID: source.CourseID, CourseTitle: source.CourseTitle,
		Position: source.Position, LessonVersionID: source.LessonVersionID,
		VersionNumber: source.VersionNumber, VersionStatus: source.VersionStatus,
		Title: source.Title, Description: cloneLegacyString(source.Description),
		PublishedAt: cloneLegacyTime(source.PublishedAt), QuestionCount: source.QuestionCount,
	}
}

func legacyLessonDetail(source contentdomain.LessonDetail) legacy.LessonDetail {
	result := legacy.LessonDetail{Lesson: legacyLesson(source.Lesson)}
	result.Questions = make([]legacy.LessonQuestion, 0, len(source.Questions))
	for _, question := range source.Questions {
		result.Questions = append(result.Questions, legacyCatalogLessonQuestion(question))
	}
	return result
}

func legacyCatalogLessonQuestion(source contentdomain.LessonQuestion) legacy.LessonQuestion {
	result := legacy.LessonQuestion{
		ID: source.ID, LessonVersionID: source.LessonVersionID,
		QuestionNumber: source.QuestionNumber, Prompt: source.Prompt,
		ExpectedAnswer: source.ExpectedAnswer, AnswerType: source.AnswerType,
		ExpectedExplanation: cloneLegacyString(source.ExpectedExplanation),
		Note:                cloneLegacyString(source.Note),
		CreatedAt:           source.CreatedAt, UpdatedAt: source.UpdatedAt,
		Options:              make([]legacy.QuestionOption, 0, len(source.Options)),
		Criteria:             make([]legacy.QuestionCriterion, 0, len(source.Criteria)),
		CommonMistakes:       make([]legacy.CommonMistake, 0, len(source.CommonMistakes)),
		BiblePassages:        make([]legacy.BiblePassage, 0, len(source.BiblePassages)),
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

func contentImportDraftLesson(source legacy.ImportDraftLessonParams) contentdomain.ImportDraftLessonParams {
	result := contentdomain.ImportDraftLessonParams{
		CourseID: source.CourseID, Title: source.Title,
		Description: cloneLegacyString(source.Description), CreatedByStaffID: source.CreatedByStaffID,
		Questions: make([]contentdomain.ImportDraftQuestionParams, 0, len(source.Questions)),
	}
	for _, question := range source.Questions {
		item := contentdomain.ImportDraftQuestionParams{
			Number: question.Number, Prompt: question.Prompt, AnswerType: question.AnswerType,
			ExpectedAnswer:      question.ExpectedAnswer,
			ExpectedExplanation: cloneLegacyString(question.ExpectedExplanation),
			Note:                cloneLegacyString(question.Note),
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
				TranslationName: cloneLegacyString(passage.TranslationName),
				PassageText:     cloneLegacyString(passage.PassageText),
				SourceNote:      cloneLegacyString(passage.SourceNote),
			})
		}
		result.Questions = append(result.Questions, item)
	}
	return result
}

func contentCreateQuestion(source legacy.CreateQuestionParams) contentdomain.CreateQuestionParams {
	result := contentdomain.CreateQuestionParams{
		LessonVersionID: source.LessonVersionID, QuestionNumber: source.QuestionNumber,
		Prompt: source.Prompt, ExpectedAnswer: source.ExpectedAnswer, AnswerType: source.AnswerType,
		ExpectedExplanation: cloneLegacyString(source.ExpectedExplanation),
		Note:                cloneLegacyString(source.Note), CreatedByStaffID: source.CreatedByStaffID,
		Options:              make([]contentdomain.QuestionOptionInput, 0, len(source.Options)),
		Criteria:             make([]contentdomain.QuestionCriterionInput, 0, len(source.Criteria)),
		CommonMistakes:       make([]contentdomain.CommonMistake, 0, len(source.CommonMistakes)),
		BiblePassages:        make([]contentdomain.BiblePassageInput, 0, len(source.BiblePassages)),
	}
	for _, option := range source.Options {
		result.Options = append(result.Options, contentdomain.QuestionOptionInput{
			Key: option.Key, Text: option.Text, IsCorrect: option.IsCorrect,
		})
	}
	for _, criterion := range source.Criteria {
		result.Criteria = append(result.Criteria, contentdomain.QuestionCriterionInput{
			Key: criterion.Key, Description: criterion.Description,
			Weight: criterion.Weight, Required: criterion.Required,
		})
	}
	for _, mistake := range source.CommonMistakes {
		result.CommonMistakes = append(result.CommonMistakes, contentdomain.CommonMistake{
			Text: mistake.Text, Explanation: mistake.Explanation,
		})
	}
	for _, passage := range source.BiblePassages {
		result.BiblePassages = append(result.BiblePassages, contentdomain.BiblePassageInput{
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
