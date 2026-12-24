package api

import (
	"time"

	contentdomain "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/domain"
)

func mapCourse(source contentdomain.Course) Course {
	return Course{
		ID: source.ID, CategoryID: source.CategoryID, CategoryTitle: source.CategoryTitle,
		Slug: source.Slug, Title: source.Title, Description: cloneString(source.Description),
		Status: source.Status, PublishedAt: cloneTime(source.PublishedAt),
		CreatedAt: source.CreatedAt, UpdatedAt: source.UpdatedAt, LessonCount: source.LessonCount,
	}
}

func mapCourseCategory(source contentdomain.CourseCategory) CourseCategory {
	return CourseCategory{
		ID: source.ID, Title: source.Title, SortOrder: source.SortOrder, CourseCount: source.CourseCount,
	}
}

func mapLesson(source contentdomain.Lesson) Lesson {
	return Lesson{
		ID: source.ID, CourseID: source.CourseID, CourseTitle: source.CourseTitle,
		Position: source.Position, LessonVersionID: source.LessonVersionID,
		VersionNumber: source.VersionNumber, Title: source.Title,
		Description: cloneString(source.Description), PublishedAt: cloneTime(source.PublishedAt),
		QuestionCount: source.QuestionCount,
	}
}

func mapStaffLesson(source contentdomain.StaffLesson) StaffLesson {
	return StaffLesson{
		ID: source.ID, CourseID: source.CourseID, CourseTitle: source.CourseTitle,
		Position: source.Position, LessonVersionID: source.LessonVersionID,
		VersionNumber: source.VersionNumber, VersionStatus: source.VersionStatus,
		Title: source.Title, Description: cloneString(source.Description),
		PublishedAt: cloneTime(source.PublishedAt), QuestionCount: source.QuestionCount,
	}
}

func mapLessonQuestion(source contentdomain.LessonQuestion) LessonQuestion {
	result := LessonQuestion{
		ID: source.ID, LessonVersionID: source.LessonVersionID,
		QuestionNumber: source.QuestionNumber, Prompt: source.Prompt,
		AnswerType: source.AnswerType, CreatedAt: source.CreatedAt, UpdatedAt: source.UpdatedAt,
		Options: make([]QuestionOption, 0, len(source.Options)),
	}
	for _, option := range source.Options {
		// Learner projections intentionally never carry the correctness flag.
		result.Options = append(result.Options, QuestionOption{
			ID: option.ID, Key: option.Key, Text: option.Text,
		})
	}
	return result
}

func mapStaffQuestion(source contentdomain.LessonQuestion) StaffQuestion {
	result := StaffQuestion{
		ID: source.ID, LessonVersionID: source.LessonVersionID,
		QuestionNumber: source.QuestionNumber, Prompt: source.Prompt,
		ExpectedAnswer: source.ExpectedAnswer, AnswerType: source.AnswerType,
		ExpectedExplanation: cloneString(source.ExpectedExplanation),
		Note:                cloneString(source.Note), CreatedAt: source.CreatedAt, UpdatedAt: source.UpdatedAt,
		Options:        make([]QuestionOption, 0, len(source.Options)),
		Criteria:       make([]QuestionCriterion, 0, len(source.Criteria)),
		CommonMistakes: make([]CommonMistake, 0, len(source.CommonMistakes)),
		BiblePassages:  make([]BiblePassage, 0, len(source.BiblePassages)),
	}
	for _, option := range source.Options {
		result.Options = append(result.Options, QuestionOption{
			ID: option.ID, Key: option.Key, Text: option.Text, IsCorrect: option.IsCorrect,
		})
	}
	for _, criterion := range source.Criteria {
		result.Criteria = append(result.Criteria, QuestionCriterion{
			Key: criterion.Key, Description: criterion.Description,
			Weight: criterion.Weight, Required: criterion.Required,
		})
	}
	for _, mistake := range source.CommonMistakes {
		result.CommonMistakes = append(result.CommonMistakes, CommonMistake{
			Text: mistake.Text, Explanation: mistake.Explanation,
		})
	}
	for _, passage := range source.BiblePassages {
		result.BiblePassages = append(result.BiblePassages, mapBiblePassage(passage))
	}
	return result
}

func mapBiblePassage(source contentdomain.BiblePassage) BiblePassage {
	return BiblePassage{
		ID: source.ID, BookName: source.BookName, Chapter: source.Chapter,
		StartVerse: source.StartVerse, EndVerse: source.EndVerse,
		TranslationName: cloneString(source.TranslationName),
		PassageText:     cloneString(source.PassageText), SourceNote: cloneString(source.SourceNote),
	}
}

func mapLessonDetail(source contentdomain.LessonDetail) LessonDetail {
	result := LessonDetail{
		Lesson:    mapLesson(source.Lesson),
		Questions: make([]LessonQuestion, 0, len(source.Questions)),
	}
	for _, question := range source.Questions {
		result.Questions = append(result.Questions, mapLessonQuestion(question))
	}
	return result
}

func cloneString(value *string) *string {
	if value == nil {
		return nil
	}
	cloned := *value
	return &cloned
}

func cloneBool(value *bool) *bool {
	if value == nil {
		return nil
	}
	cloned := *value
	return &cloned
}

func cloneTime(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	cloned := *value
	return &cloned
}
