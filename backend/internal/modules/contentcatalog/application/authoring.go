package application

import (
	"context"
	"io"
	"strings"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/ports"
)

// AuthoringDependencies keeps each persistence capability behind its own port.
// This avoids coupling application use cases to a concrete aggregate repository.
type AuthoringDependencies struct {
	Catalog               ports.StaffCatalogReader
	Categories            ports.CategoryWriter
	Courses               ports.CourseWriter
	Lessons               ports.LessonWriter
	Questions             ports.QuestionWriter
	Publication           ports.PublicationWriter
	DocumentParser        ports.LessonDocumentParser
	DocumentTextExtractor ports.LessonDocumentTextExtractor
}

// AuthoringService contains staff-only content management use cases. Staff
// authorization is performed by the inbound adapter before calling this layer.
type AuthoringService struct {
	catalog               ports.StaffCatalogReader
	categories            ports.CategoryWriter
	courses               ports.CourseWriter
	lessons               ports.LessonWriter
	questions             ports.QuestionWriter
	publication           ports.PublicationWriter
	documentParser        ports.LessonDocumentParser
	documentTextExtractor ports.LessonDocumentTextExtractor
}

func NewAuthoringService(deps AuthoringDependencies) *AuthoringService {
	return &AuthoringService{
		catalog: deps.Catalog, categories: deps.Categories, courses: deps.Courses,
		lessons: deps.Lessons, questions: deps.Questions, publication: deps.Publication,
		documentParser: deps.DocumentParser, documentTextExtractor: deps.DocumentTextExtractor,
	}
}

func (s *AuthoringService) ListCoursesForStaff(ctx context.Context) ([]domain.Course, error) {
	return s.catalog.ListCoursesForStaff(ctx)
}

func (s *AuthoringService) ListLessonsForStaffByCourseID(ctx context.Context, courseID int64) ([]domain.StaffLesson, error) {
	if courseID <= 0 {
		return nil, domain.ErrInvalidContent
	}
	return s.catalog.ListLessonsForStaffByCourseID(ctx, courseID)
}

func (s *AuthoringService) ListQuestionsForStaffVersion(ctx context.Context, lessonVersionID int64) ([]domain.LessonQuestion, error) {
	if lessonVersionID <= 0 {
		return nil, domain.ErrInvalidContent
	}
	return s.catalog.ListQuestionsForStaffVersion(ctx, lessonVersionID)
}

// ListCourseCategoriesForStaff includes empty categories so administrators can
// prepare content before the first course is published.
func (s *AuthoringService) ListCourseCategoriesForStaff(ctx context.Context) ([]domain.CourseCategory, error) {
	return s.catalog.ListCourseCategoriesForStaff(ctx)
}

func (s *AuthoringService) CreateCourseCategory(ctx context.Context, title string, createdByStaffID int64) (domain.CourseCategory, error) {
	title = strings.TrimSpace(title)
	if createdByStaffID <= 0 {
		return domain.CourseCategory{}, domain.ErrInvalidContent
	}
	if err := domain.ValidateCategoryTitle(title); err != nil {
		return domain.CourseCategory{}, err
	}
	return s.categories.CreateCourseCategory(ctx, title, createdByStaffID)
}

func (s *AuthoringService) CreateDraftCourse(ctx context.Context, params domain.CreateCourseParams) (domain.Course, error) {
	params.Slug = strings.TrimSpace(params.Slug)
	params.Title = strings.TrimSpace(params.Title)
	if err := params.Validate(); err != nil {
		return domain.Course{}, err
	}
	return s.courses.CreateDraftCourse(ctx, params)
}

func (s *AuthoringService) CreateDraftLesson(ctx context.Context, params domain.CreateLessonParams) (domain.Lesson, error) {
	params.Title = strings.TrimSpace(params.Title)
	if err := params.Validate(); err != nil {
		return domain.Lesson{}, err
	}
	return s.lessons.CreateDraftLesson(ctx, params)
}

func (s *AuthoringService) UpdateDraftLessonVersion(ctx context.Context, versionID int64, title string, description *string, updatedByStaffID int64) error {
	title = strings.TrimSpace(title)
	if versionID <= 0 || updatedByStaffID <= 0 || title == "" ||
		len(title) > domain.MaxLessonTitleBytes ||
		(description != nil && len(*description) > domain.MaxLessonDescriptionBytes) {
		return domain.ErrInvalidContent
	}
	return s.lessons.UpdateDraftLessonVersion(ctx, versionID, title, description, updatedByStaffID)
}

func (s *AuthoringService) CreateDraftRevision(ctx context.Context, lessonID, createdByStaffID int64) (domain.Lesson, error) {
	if lessonID <= 0 || createdByStaffID < 0 {
		return domain.Lesson{}, domain.ErrInvalidContent
	}
	return s.lessons.CreateDraftRevision(ctx, lessonID, createdByStaffID)
}

func (s *AuthoringService) ImportDraftLesson(ctx context.Context, params domain.ImportDraftLessonParams) (domain.Lesson, error) {
	params.Title = strings.TrimSpace(params.Title)
	if params.Description != nil {
		value := strings.TrimSpace(*params.Description)
		if value == "" {
			params.Description = nil
		} else {
			params.Description = &value
		}
	}
	for index := range params.Questions {
		question := &params.Questions[index]
		question.Prompt = strings.TrimSpace(question.Prompt)
		question.AnswerType = strings.TrimSpace(question.AnswerType)
		question.ExpectedAnswer = strings.TrimSpace(question.ExpectedAnswer)
		if question.ExpectedExplanation != nil {
			value := strings.TrimSpace(*question.ExpectedExplanation)
			question.ExpectedExplanation = &value
		}
		if question.Note != nil {
			value := strings.TrimSpace(*question.Note)
			question.Note = &value
		}
		for optionIndex := range question.Options {
			question.Options[optionIndex].Text = strings.TrimSpace(question.Options[optionIndex].Text)
		}
		for passageIndex := range question.BiblePassages {
			question.BiblePassages[passageIndex].BookName = strings.TrimSpace(question.BiblePassages[passageIndex].BookName)
		}
	}
	if err := params.Validate(); err != nil {
		return domain.Lesson{}, err
	}
	return s.lessons.ImportDraftLesson(ctx, params)
}

// ExtractLessonDocumentText returns the bounded text representation used by the
// staff preview endpoint. It never writes or publishes content.
func (s *AuthoringService) ExtractLessonDocumentText(input io.Reader) (string, error) {
	if s.documentTextExtractor == nil {
		return "", domain.ErrInvalidState
	}
	return s.documentTextExtractor.ExtractText(input)
}

// ImportLessonDocument parses and validates an uploaded lesson before delegating
// to the same atomic draft persistence use case used by non-DOCX authoring.
func (s *AuthoringService) ImportLessonDocument(
	ctx context.Context,
	courseID int64,
	input io.Reader,
	createdByStaffID int64,
) (domain.Lesson, error) {
	if courseID <= 0 || createdByStaffID <= 0 {
		return domain.Lesson{}, domain.ErrInvalidContent
	}
	if s.documentParser == nil {
		return domain.Lesson{}, domain.ErrInvalidState
	}
	parsed, err := s.documentParser.ParseLessonDocument(input)
	if err != nil {
		return domain.Lesson{}, err
	}
	if err := parsed.Validate(); err != nil {
		return domain.Lesson{}, err
	}
	params := domain.ImportDraftLessonParams{
		CourseID: courseID, Title: parsed.Title, Description: parsed.Description,
		Questions: parsed.Questions, CreatedByStaffID: createdByStaffID,
	}
	return s.ImportDraftLesson(ctx, params)
}

func (s *AuthoringService) CreateQuestion(ctx context.Context, params domain.CreateQuestionParams) (domain.LessonQuestion, error) {
	normalizeQuestionParams(&params)
	if err := params.Validate(); err != nil {
		return domain.LessonQuestion{}, err
	}
	return s.questions.CreateQuestionWithMaterials(ctx, params)
}

func (s *AuthoringService) UpdateQuestion(ctx context.Context, questionID int64, params domain.CreateQuestionParams, updatedByStaffID int64) (domain.LessonQuestion, error) {
	normalizeQuestionParams(&params)
	if questionID <= 0 || updatedByStaffID <= 0 {
		return domain.LessonQuestion{}, domain.ErrInvalidContent
	}
	if err := params.Validate(); err != nil {
		return domain.LessonQuestion{}, err
	}
	return s.questions.UpdateQuestionWithMaterials(ctx, questionID, params, updatedByStaffID)
}

func normalizeQuestionParams(params *domain.CreateQuestionParams) {
	params.Prompt = strings.TrimSpace(params.Prompt)
	params.ExpectedAnswer = strings.TrimSpace(params.ExpectedAnswer)
	params.AnswerType = strings.TrimSpace(params.AnswerType)
}

func (s *AuthoringService) PublishLessonVersion(ctx context.Context, versionID, publishedByStaffID int64) error {
	if versionID <= 0 || publishedByStaffID < 0 {
		return domain.ErrInvalidContent
	}
	return s.publication.PublishLessonVersion(ctx, versionID, publishedByStaffID)
}

func (s *AuthoringService) PublishCourse(ctx context.Context, courseID, publishedByStaffID int64) error {
	if courseID <= 0 || publishedByStaffID < 0 {
		return domain.ErrInvalidContent
	}
	return s.publication.PublishCourse(ctx, courseID, publishedByStaffID)
}
