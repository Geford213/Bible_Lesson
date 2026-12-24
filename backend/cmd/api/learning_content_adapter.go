package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	contentcatalogapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/api"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/service"
)

// learningContentAdapter is the Composition Root compatibility bridge between
// Content Catalog's public API and the existing Learning application service.
// It adapts both published catalog metadata and trusted immutable question
// content; Course Runs and student progress remain owned by Learning.
type learningContentAdapter struct {
	catalog contentcatalogapi.Catalog
	reader  contentcatalogapi.LearningContent
}

func newLearningContentAdapter(
	catalog contentcatalogapi.Catalog,
	reader contentcatalogapi.LearningContent,
) *learningContentAdapter {
	return &learningContentAdapter{catalog: catalog, reader: reader}
}

func (a *learningContentAdapter) ListPublishedCourses(ctx context.Context) ([]domain.Course, error) {
	if a == nil || a.catalog == nil {
		return nil, domain.ErrInvalidState
	}
	values, err := a.catalog.ListCourses(ctx)
	if err != nil {
		return nil, mapLearningContentError(err)
	}
	result := make([]domain.Course, 0, len(values))
	for _, value := range values {
		result = append(result, legacyCatalogCourse(value))
	}
	return result, nil
}

func (a *learningContentAdapter) ListPublishedCourseCategories(ctx context.Context) ([]domain.CourseCategory, error) {
	if a == nil || a.catalog == nil {
		return nil, domain.ErrInvalidState
	}
	values, err := a.catalog.ListCourseCategories(ctx)
	if err != nil {
		return nil, mapLearningContentError(err)
	}
	result := make([]domain.CourseCategory, 0, len(values))
	for _, value := range values {
		result = append(result, domain.CourseCategory{
			ID: value.ID, Title: value.Title, SortOrder: value.SortOrder, CourseCount: value.CourseCount,
		})
	}
	return result, nil
}

func (a *learningContentAdapter) GetPublishedCourseByID(
	ctx context.Context,
	courseID int64,
) (domain.Course, error) {
	if a == nil || a.catalog == nil {
		return domain.Course{}, domain.ErrInvalidState
	}
	value, err := a.catalog.GetCourse(ctx, courseID)
	if err != nil {
		return domain.Course{}, mapLearningContentError(err)
	}
	return legacyCatalogCourse(value), nil
}

func (a *learningContentAdapter) ListPublishedLessonsByCourseID(
	ctx context.Context,
	courseID int64,
) ([]domain.Lesson, error) {
	if a == nil || a.catalog == nil {
		return nil, domain.ErrInvalidState
	}
	values, err := a.catalog.ListCourseLessons(ctx, courseID)
	if err != nil {
		return nil, mapLearningContentError(err)
	}
	result := make([]domain.Lesson, 0, len(values))
	for _, value := range values {
		result = append(result, legacyCatalogLesson(value))
	}
	return result, nil
}

func (a *learningContentAdapter) GetPublishedLessonByID(
	ctx context.Context,
	lessonID int64,
) (domain.Lesson, error) {
	if a == nil || a.catalog == nil {
		return domain.Lesson{}, domain.ErrInvalidState
	}
	value, err := a.catalog.GetLesson(ctx, lessonID)
	if err != nil {
		return domain.Lesson{}, mapLearningContentError(err)
	}
	return legacyCatalogLesson(value), nil
}

func (a *learningContentAdapter) GetPublishedLessonInCourse(
	ctx context.Context,
	courseID, lessonID int64,
) (domain.Lesson, error) {
	if a == nil || a.catalog == nil {
		return domain.Lesson{}, domain.ErrInvalidState
	}
	value, err := a.catalog.GetLessonInCourse(ctx, courseID, lessonID)
	if err != nil {
		return domain.Lesson{}, mapLearningContentError(err)
	}
	return legacyCatalogLesson(value), nil
}

func (a *learningContentAdapter) GetLessonVersionByID(
	ctx context.Context,
	lessonID, versionID int64,
) (service.LearningContentVersion, error) {
	if a == nil || a.reader == nil {
		return service.LearningContentVersion{}, domain.ErrInvalidState
	}
	version, err := a.reader.GetLessonVersionByID(ctx, lessonID, versionID)
	if err != nil {
		return service.LearningContentVersion{}, mapLearningContentError(err)
	}
	return service.LearningContentVersion{
		ID: version.ID, LessonID: version.LessonID, Status: version.Status,
	}, nil
}

func (a *learningContentAdapter) ListQuestionsForVersion(
	ctx context.Context,
	versionID int64,
) ([]domain.LessonQuestion, error) {
	if a == nil || a.reader == nil {
		return nil, domain.ErrInvalidState
	}
	questions, err := a.reader.ListQuestionsForVersion(ctx, versionID)
	if err != nil {
		return nil, mapLearningContentError(err)
	}
	result := make([]domain.LessonQuestion, 0, len(questions))
	for _, question := range questions {
		result = append(result, legacyLearningQuestion(question))
	}
	return result, nil
}

func legacyCatalogCourse(source contentcatalogapi.Course) domain.Course {
	return domain.Course{
		ID: source.ID, CategoryID: source.CategoryID, CategoryTitle: source.CategoryTitle,
		Slug: source.Slug, Title: source.Title, Description: cloneContentString(source.Description),
		Status: source.Status, PublishedAt: cloneContentTime(source.PublishedAt),
		CreatedAt: source.CreatedAt, UpdatedAt: source.UpdatedAt, LessonCount: source.LessonCount,
	}
}

func legacyCatalogLesson(source contentcatalogapi.Lesson) domain.Lesson {
	return domain.Lesson{
		ID: source.ID, CourseID: source.CourseID, CourseTitle: source.CourseTitle,
		Position: source.Position, LessonVersionID: source.LessonVersionID,
		VersionNumber: source.VersionNumber, Title: source.Title,
		Description: cloneContentString(source.Description), PublishedAt: cloneContentTime(source.PublishedAt),
		QuestionCount: source.QuestionCount,
	}
}

func legacyLearningQuestion(source contentcatalogapi.LearningQuestion) domain.LessonQuestion {
	result := domain.LessonQuestion{
		ID: source.ID, LessonVersionID: source.LessonVersionID,
		QuestionNumber: source.QuestionNumber, Prompt: source.Prompt,
		ExpectedAnswer: source.ExpectedAnswer, AnswerType: source.AnswerType,
		ExpectedExplanation: cloneContentString(source.ExpectedExplanation),
		Note:                cloneContentString(source.Note),
		CreatedAt:           source.CreatedAt, UpdatedAt: source.UpdatedAt,
		Options:        make([]domain.QuestionOption, 0, len(source.Options)),
		Criteria:       make([]domain.QuestionCriterion, 0, len(source.Criteria)),
		CommonMistakes: make([]domain.CommonMistake, 0, len(source.CommonMistakes)),
		BiblePassages:  make([]domain.BiblePassage, 0, len(source.BiblePassages)),
	}
	for _, option := range source.Options {
		result.Options = append(result.Options, domain.QuestionOption{
			ID: option.ID, Key: option.Key, Text: option.Text, IsCorrect: option.IsCorrect,
		})
	}
	for _, criterion := range source.Criteria {
		result.Criteria = append(result.Criteria, domain.QuestionCriterion{
			Key: criterion.Key, Description: criterion.Description,
			Weight: criterion.Weight, Required: criterion.Required,
		})
	}
	for _, mistake := range source.CommonMistakes {
		result.CommonMistakes = append(result.CommonMistakes, domain.CommonMistake{
			Text: mistake.Text, Explanation: mistake.Explanation,
		})
	}
	for _, passage := range source.BiblePassages {
		result.BiblePassages = append(result.BiblePassages, domain.BiblePassage{
			ID: passage.ID, BookName: passage.BookName, Chapter: passage.Chapter,
			StartVerse: passage.StartVerse, EndVerse: passage.EndVerse,
			TranslationName: cloneContentString(passage.TranslationName),
			PassageText:     cloneContentString(passage.PassageText),
			SourceNote:      cloneContentString(passage.SourceNote),
		})
	}
	return result
}

func cloneContentString(value *string) *string {
	if value == nil {
		return nil
	}
	copyValue := *value
	return &copyValue
}

func cloneContentTime(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	copyValue := *value
	return &copyValue
}

func mapLearningContentError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, contentcatalogapi.ErrNotFound):
		return fmt.Errorf("%w: %w", domain.ErrNotFound, err)
	case errors.Is(err, contentcatalogapi.ErrConflict):
		return fmt.Errorf("%w: %w", domain.ErrConflict, err)
	case errors.Is(err, contentcatalogapi.ErrInvalidInput):
		return fmt.Errorf("%w: %w", domain.ErrInvalidInput, err)
	case errors.Is(err, contentcatalogapi.ErrInvalidState):
		return fmt.Errorf("%w: %w", domain.ErrInvalidState, err)
	default:
		return err
	}
}

var (
	_ service.CatalogStore         = (*learningContentAdapter)(nil)
	_ service.QuestionStore        = (*learningContentAdapter)(nil)
	_ service.LearningContentStore = (*learningContentAdapter)(nil)
)
