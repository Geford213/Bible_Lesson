package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/bibletext"
	legacy "github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	contentcatalogdocx "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/adapters/docx"
	contentcatalogpostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/adapters/postgres"
	contentcatalogapplication "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/application"
	contentdomain "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/ports"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/service"
	"github.com/jackc/pgx/v5/pgxpool"
)

// contentCatalogRepositoryTestAdapter keeps the pre-module integration tests
// useful while routing their calls through the new Content Catalog module.
// It is test-only: production no longer has the legacy CatalogRepository or
// ContentRepository implementations.
type contentCatalogRepositoryTestAdapter struct {
	catalog   *contentcatalogapplication.CatalogService
	authoring *contentcatalogapplication.AuthoringService
	learning  *contentcatalogapplication.LearningContentService
}

func newContentCatalogRepositoryTestAdapter(pool *pgxpool.Pool) *contentCatalogRepositoryTestAdapter {
	store := contentcatalogpostgres.NewStore(pool, repositoryTestBibleChapterResolver{})
	docx := contentcatalogdocx.NewAdapter()
	return &contentCatalogRepositoryTestAdapter{
		catalog: contentcatalogapplication.NewCatalogService(store),
		authoring: contentcatalogapplication.NewAuthoringService(contentcatalogapplication.AuthoringDependencies{
			Catalog: store, Categories: store, Courses: store, Lessons: store,
			Questions: store, Publication: store,
			DocumentParser: docx, DocumentTextExtractor: docx,
		}),
		learning: contentcatalogapplication.NewLearningContentService(store),
	}
}

// NewCatalogRepository intentionally exists only in tests during the remaining
// legacy integration-suite migration. It delegates to the Content Catalog
// PostgreSQL adapter instead of constructing the removed repository.
func NewCatalogRepository(pool *pgxpool.Pool) *contentCatalogRepositoryTestAdapter {
	return newContentCatalogRepositoryTestAdapter(pool)
}

// NewContentRepository is the test-only equivalent for the former content
// repository. Question reads are delegated to the module's trusted read port.
func NewContentRepository(pool *pgxpool.Pool) *contentCatalogRepositoryTestAdapter {
	return newContentCatalogRepositoryTestAdapter(pool)
}

type repositoryTestBibleChapterResolver struct{}

func (repositoryTestBibleChapterResolver) ResolveBibleChapter(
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

func (a *contentCatalogRepositoryTestAdapter) ListPublishedCourseCategories(
	ctx context.Context,
) ([]legacy.CourseCategory, error) {
	values, err := a.catalog.ListCourseCategories(ctx)
	if err != nil {
		return nil, legacyContentCatalogTestError(err)
	}
	result := make([]legacy.CourseCategory, 0, len(values))
	for _, value := range values {
		result = append(result, legacy.CourseCategory{
			ID: value.ID, Title: value.Title, SortOrder: value.SortOrder, CourseCount: value.CourseCount,
		})
	}
	return result, nil
}

func (a *contentCatalogRepositoryTestAdapter) ListPublishedCourses(ctx context.Context) ([]legacy.Course, error) {
	values, err := a.catalog.ListCourses(ctx)
	if err != nil {
		return nil, legacyContentCatalogTestError(err)
	}
	result := make([]legacy.Course, 0, len(values))
	for _, value := range values {
		result = append(result, legacyContentCatalogTestCourse(value))
	}
	return result, nil
}

func (a *contentCatalogRepositoryTestAdapter) GetPublishedCourseByID(
	ctx context.Context,
	courseID int64,
) (legacy.Course, error) {
	value, err := a.catalog.GetCourse(ctx, courseID)
	if err != nil {
		return legacy.Course{}, legacyContentCatalogTestError(err)
	}
	return legacyContentCatalogTestCourse(value), nil
}

func (a *contentCatalogRepositoryTestAdapter) ListPublishedLessonsByCourseID(
	ctx context.Context,
	courseID int64,
) ([]legacy.Lesson, error) {
	values, err := a.catalog.ListCourseLessons(ctx, courseID)
	if err != nil {
		return nil, legacyContentCatalogTestError(err)
	}
	result := make([]legacy.Lesson, 0, len(values))
	for _, value := range values {
		result = append(result, legacyContentCatalogTestLesson(value))
	}
	return result, nil
}

func (a *contentCatalogRepositoryTestAdapter) GetPublishedLessonByID(
	ctx context.Context,
	lessonID int64,
) (legacy.Lesson, error) {
	value, err := a.catalog.GetLesson(ctx, lessonID)
	if err != nil {
		return legacy.Lesson{}, legacyContentCatalogTestError(err)
	}
	return legacyContentCatalogTestLesson(value), nil
}

func (a *contentCatalogRepositoryTestAdapter) GetPublishedLessonInCourse(
	ctx context.Context,
	courseID, lessonID int64,
) (legacy.Lesson, error) {
	value, err := a.catalog.GetLessonInCourse(ctx, courseID, lessonID)
	if err != nil {
		return legacy.Lesson{}, legacyContentCatalogTestError(err)
	}
	return legacyContentCatalogTestLesson(value), nil
}

func (a *contentCatalogRepositoryTestAdapter) ListCoursesForStaff(ctx context.Context) ([]legacy.Course, error) {
	values, err := a.authoring.ListCoursesForStaff(ctx)
	if err != nil {
		return nil, legacyContentCatalogTestError(err)
	}
	result := make([]legacy.Course, 0, len(values))
	for _, value := range values {
		result = append(result, legacyContentCatalogTestCourse(value))
	}
	return result, nil
}

func (a *contentCatalogRepositoryTestAdapter) ListLessonsForStaffByCourseID(
	ctx context.Context,
	courseID int64,
) ([]legacy.StaffLesson, error) {
	values, err := a.authoring.ListLessonsForStaffByCourseID(ctx, courseID)
	if err != nil {
		return nil, legacyContentCatalogTestError(err)
	}
	result := make([]legacy.StaffLesson, 0, len(values))
	for _, value := range values {
		result = append(result, legacyContentCatalogTestStaffLesson(value))
	}
	return result, nil
}

func (a *contentCatalogRepositoryTestAdapter) ListQuestionsForStaffVersion(
	ctx context.Context,
	versionID int64,
) ([]legacy.LessonQuestion, error) {
	values, err := a.authoring.ListQuestionsForStaffVersion(ctx, versionID)
	if err != nil {
		return nil, legacyContentCatalogTestError(err)
	}
	result := make([]legacy.LessonQuestion, 0, len(values))
	for _, value := range values {
		result = append(result, legacyContentCatalogTestQuestion(value))
	}
	return result, nil
}

func (a *contentCatalogRepositoryTestAdapter) ListQuestionsForVersion(
	ctx context.Context,
	versionID int64,
) ([]legacy.LessonQuestion, error) {
	values, err := a.learning.ListQuestionsForVersion(ctx, versionID)
	if err != nil {
		return nil, legacyContentCatalogTestError(err)
	}
	result := make([]legacy.LessonQuestion, 0, len(values))
	for _, value := range values {
		result = append(result, legacyContentCatalogTestQuestion(value))
	}
	return result, nil
}

func (a *contentCatalogRepositoryTestAdapter) ListCourseCategoriesForStaff(
	ctx context.Context,
) ([]legacy.CourseCategory, error) {
	values, err := a.authoring.ListCourseCategoriesForStaff(ctx)
	if err != nil {
		return nil, legacyContentCatalogTestError(err)
	}
	result := make([]legacy.CourseCategory, 0, len(values))
	for _, value := range values {
		result = append(result, legacy.CourseCategory{
			ID: value.ID, Title: value.Title, SortOrder: value.SortOrder, CourseCount: value.CourseCount,
		})
	}
	return result, nil
}

func (a *contentCatalogRepositoryTestAdapter) CreateCourseCategory(
	ctx context.Context,
	title string,
	createdByStaffID int64,
) (legacy.CourseCategory, error) {
	value, err := a.authoring.CreateCourseCategory(ctx, title, createdByStaffID)
	if err != nil {
		return legacy.CourseCategory{}, legacyContentCatalogTestError(err)
	}
	return legacy.CourseCategory{
		ID: value.ID, Title: value.Title, SortOrder: value.SortOrder, CourseCount: value.CourseCount,
	}, nil
}

func (a *contentCatalogRepositoryTestAdapter) CreateDraftCourse(
	ctx context.Context,
	params legacy.CreateCourseParams,
) (legacy.Course, error) {
	value, err := a.authoring.CreateDraftCourse(ctx, contentdomain.CreateCourseParams{
		CategoryID: params.CategoryID, Slug: params.Slug, Title: params.Title,
		Description: legacyContentCatalogTestString(params.Description), CreatedByStaffID: params.CreatedByStaffID,
	})
	if err != nil {
		return legacy.Course{}, legacyContentCatalogTestError(err)
	}
	return legacyContentCatalogTestCourse(value), nil
}

func (a *contentCatalogRepositoryTestAdapter) CreateDraftLesson(
	ctx context.Context,
	params legacy.CreateLessonParams,
) (legacy.Lesson, error) {
	value, err := a.authoring.CreateDraftLesson(ctx, contentdomain.CreateLessonParams{
		CourseID: params.CourseID, Title: params.Title,
		Description: legacyContentCatalogTestString(params.Description), CreatedByStaffID: params.CreatedByStaffID,
	})
	if err != nil {
		return legacy.Lesson{}, legacyContentCatalogTestError(err)
	}
	return legacyContentCatalogTestLesson(value), nil
}

func (a *contentCatalogRepositoryTestAdapter) UpdateDraftLessonVersion(
	ctx context.Context,
	versionID int64,
	title string,
	description *string,
	updatedByStaffID int64,
) error {
	return legacyContentCatalogTestError(a.authoring.UpdateDraftLessonVersion(
		ctx, versionID, title, legacyContentCatalogTestString(description), updatedByStaffID,
	))
}

func (a *contentCatalogRepositoryTestAdapter) CreateDraftRevision(
	ctx context.Context,
	lessonID, createdByStaffID int64,
) (legacy.Lesson, error) {
	value, err := a.authoring.CreateDraftRevision(ctx, lessonID, createdByStaffID)
	if err != nil {
		return legacy.Lesson{}, legacyContentCatalogTestError(err)
	}
	return legacyContentCatalogTestLesson(value), nil
}

func (a *contentCatalogRepositoryTestAdapter) ImportDraftLesson(
	ctx context.Context,
	params legacy.ImportDraftLessonParams,
) (legacy.Lesson, error) {
	value, err := a.authoring.ImportDraftLesson(ctx, legacyContentCatalogTestImportParams(params))
	if err != nil {
		return legacy.Lesson{}, legacyContentCatalogTestError(err)
	}
	return legacyContentCatalogTestLesson(value), nil
}

func (a *contentCatalogRepositoryTestAdapter) CreateQuestionWithMaterials(
	ctx context.Context,
	params legacy.CreateQuestionParams,
) (legacy.LessonQuestion, error) {
	value, err := a.authoring.CreateQuestion(ctx, legacyContentCatalogTestQuestionParams(params))
	if err != nil {
		return legacy.LessonQuestion{}, legacyContentCatalogTestError(err)
	}
	return legacyContentCatalogTestQuestion(value), nil
}

func (a *contentCatalogRepositoryTestAdapter) UpdateQuestionWithMaterials(
	ctx context.Context,
	questionID int64,
	params legacy.CreateQuestionParams,
	updatedByStaffID int64,
) (legacy.LessonQuestion, error) {
	value, err := a.authoring.UpdateQuestion(
		ctx, questionID, legacyContentCatalogTestQuestionParams(params), updatedByStaffID,
	)
	if err != nil {
		return legacy.LessonQuestion{}, legacyContentCatalogTestError(err)
	}
	return legacyContentCatalogTestQuestion(value), nil
}

func (a *contentCatalogRepositoryTestAdapter) PublishLessonVersion(
	ctx context.Context,
	versionID, staffID int64,
) error {
	return legacyContentCatalogTestError(a.authoring.PublishLessonVersion(ctx, versionID, staffID))
}

func (a *contentCatalogRepositoryTestAdapter) PublishCourse(
	ctx context.Context,
	courseID, staffID int64,
) error {
	return legacyContentCatalogTestError(a.authoring.PublishCourse(ctx, courseID, staffID))
}

func legacyContentCatalogTestCourse(value contentdomain.Course) legacy.Course {
	return legacy.Course{
		ID: value.ID, CategoryID: value.CategoryID, CategoryTitle: value.CategoryTitle,
		Slug: value.Slug, Title: value.Title, Description: legacyContentCatalogTestString(value.Description),
		Status: value.Status, PublishedAt: legacyContentCatalogTestTime(value.PublishedAt),
		CreatedAt: value.CreatedAt, UpdatedAt: value.UpdatedAt, LessonCount: value.LessonCount,
	}
}

func legacyContentCatalogTestLesson(value contentdomain.Lesson) legacy.Lesson {
	return legacy.Lesson{
		ID: value.ID, CourseID: value.CourseID, CourseTitle: value.CourseTitle,
		Position: value.Position, LessonVersionID: value.LessonVersionID,
		VersionNumber: value.VersionNumber, Title: value.Title,
		Description:   legacyContentCatalogTestString(value.Description),
		PublishedAt:   legacyContentCatalogTestTime(value.PublishedAt),
		QuestionCount: value.QuestionCount,
	}
}

func legacyContentCatalogTestStaffLesson(value contentdomain.StaffLesson) legacy.StaffLesson {
	return legacy.StaffLesson{
		ID: value.ID, CourseID: value.CourseID, CourseTitle: value.CourseTitle,
		Position: value.Position, LessonVersionID: value.LessonVersionID,
		VersionNumber: value.VersionNumber, VersionStatus: value.VersionStatus,
		Title: value.Title, Description: legacyContentCatalogTestString(value.Description),
		PublishedAt:   legacyContentCatalogTestTime(value.PublishedAt),
		QuestionCount: value.QuestionCount,
	}
}

func legacyContentCatalogTestQuestion(value contentdomain.LessonQuestion) legacy.LessonQuestion {
	result := legacy.LessonQuestion{
		ID: value.ID, LessonVersionID: value.LessonVersionID,
		QuestionNumber: value.QuestionNumber, Prompt: value.Prompt,
		ExpectedAnswer: value.ExpectedAnswer, AnswerType: value.AnswerType,
		ExpectedExplanation: legacyContentCatalogTestString(value.ExpectedExplanation),
		Note:                legacyContentCatalogTestString(value.Note),
		CreatedAt:           value.CreatedAt, UpdatedAt: value.UpdatedAt,
		Options:        make([]legacy.QuestionOption, 0, len(value.Options)),
		Criteria:       make([]legacy.QuestionCriterion, 0, len(value.Criteria)),
		CommonMistakes: make([]legacy.CommonMistake, 0, len(value.CommonMistakes)),
		BiblePassages:  make([]legacy.BiblePassage, 0, len(value.BiblePassages)),
	}
	for _, option := range value.Options {
		result.Options = append(result.Options, legacy.QuestionOption{
			ID: option.ID, Key: option.Key, Text: option.Text, IsCorrect: option.IsCorrect,
		})
	}
	for _, criterion := range value.Criteria {
		result.Criteria = append(result.Criteria, legacy.QuestionCriterion{
			Key: criterion.Key, Description: criterion.Description,
			Weight: criterion.Weight, Required: criterion.Required,
		})
	}
	for _, mistake := range value.CommonMistakes {
		result.CommonMistakes = append(result.CommonMistakes, legacy.CommonMistake{
			Text: mistake.Text, Explanation: mistake.Explanation,
		})
	}
	for _, passage := range value.BiblePassages {
		result.BiblePassages = append(result.BiblePassages, legacy.BiblePassage{
			ID: passage.ID, BookName: passage.BookName, Chapter: passage.Chapter,
			StartVerse: passage.StartVerse, EndVerse: passage.EndVerse,
			TranslationName: legacyContentCatalogTestString(passage.TranslationName),
			PassageText:     legacyContentCatalogTestString(passage.PassageText),
			SourceNote:      legacyContentCatalogTestString(passage.SourceNote),
		})
	}
	return result
}

func legacyContentCatalogTestQuestionParams(value legacy.CreateQuestionParams) contentdomain.CreateQuestionParams {
	result := contentdomain.CreateQuestionParams{
		LessonVersionID: value.LessonVersionID, QuestionNumber: value.QuestionNumber,
		Prompt: value.Prompt, ExpectedAnswer: value.ExpectedAnswer, AnswerType: value.AnswerType,
		ExpectedExplanation: legacyContentCatalogTestString(value.ExpectedExplanation),
		Note:                legacyContentCatalogTestString(value.Note), CreatedByStaffID: value.CreatedByStaffID,
		Criteria:       make([]contentdomain.QuestionCriterionInput, 0, len(value.Criteria)),
		Options:        make([]contentdomain.QuestionOptionInput, 0, len(value.Options)),
		CommonMistakes: make([]contentdomain.CommonMistake, 0, len(value.CommonMistakes)),
		BiblePassages:  make([]contentdomain.BiblePassageInput, 0, len(value.BiblePassages)),
	}
	for _, criterion := range value.Criteria {
		result.Criteria = append(result.Criteria, contentdomain.QuestionCriterionInput{
			Key: criterion.Key, Description: criterion.Description,
			Weight: criterion.Weight, Required: legacyContentCatalogTestBool(criterion.Required),
		})
	}
	for _, option := range value.Options {
		result.Options = append(result.Options, contentdomain.QuestionOptionInput{
			Key: option.Key, Text: option.Text, IsCorrect: option.IsCorrect,
		})
	}
	for _, mistake := range value.CommonMistakes {
		result.CommonMistakes = append(result.CommonMistakes, contentdomain.CommonMistake{
			Text: mistake.Text, Explanation: mistake.Explanation,
		})
	}
	for _, passage := range value.BiblePassages {
		result.BiblePassages = append(result.BiblePassages, contentdomain.BiblePassageInput{
			BookName: passage.BookName, Chapter: passage.Chapter,
			StartVerse: passage.StartVerse, EndVerse: passage.EndVerse,
			TranslationName: legacyContentCatalogTestString(passage.TranslationName),
			PassageText:     legacyContentCatalogTestString(passage.PassageText),
			SourceNote:      legacyContentCatalogTestString(passage.SourceNote),
		})
	}
	return result
}

func legacyContentCatalogTestImportParams(value legacy.ImportDraftLessonParams) contentdomain.ImportDraftLessonParams {
	result := contentdomain.ImportDraftLessonParams{
		CourseID: value.CourseID, Title: value.Title,
		Description:      legacyContentCatalogTestString(value.Description),
		CreatedByStaffID: value.CreatedByStaffID,
		Questions:        make([]contentdomain.ImportDraftQuestionParams, 0, len(value.Questions)),
	}
	for _, question := range value.Questions {
		item := contentdomain.ImportDraftQuestionParams{
			Number: question.Number, Prompt: question.Prompt, AnswerType: question.AnswerType,
			ExpectedAnswer:      question.ExpectedAnswer,
			ExpectedExplanation: legacyContentCatalogTestString(question.ExpectedExplanation),
			Note:                legacyContentCatalogTestString(question.Note),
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
				TranslationName: legacyContentCatalogTestString(passage.TranslationName),
				PassageText:     legacyContentCatalogTestString(passage.PassageText),
				SourceNote:      legacyContentCatalogTestString(passage.SourceNote),
			})
		}
		result.Questions = append(result.Questions, item)
	}
	return result
}

func legacyContentCatalogTestString(value *string) *string {
	if value == nil {
		return nil
	}
	cloned := *value
	return &cloned
}

func legacyContentCatalogTestBool(value *bool) *bool {
	if value == nil {
		return nil
	}
	cloned := *value
	return &cloned
}

func legacyContentCatalogTestTime(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	cloned := *value
	return &cloned
}

func legacyContentCatalogTestError(err error) error {
	switch {
	case err == nil:
		return nil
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

var (
	_ service.AuthoringStore = (*contentCatalogRepositoryTestAdapter)(nil)
	_ service.CatalogStore   = (*contentCatalogRepositoryTestAdapter)(nil)
	_ service.QuestionStore  = (*contentCatalogRepositoryTestAdapter)(nil)
)
