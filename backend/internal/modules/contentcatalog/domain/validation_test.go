package domain

import (
	"errors"
	"testing"
)

func TestCourseCanAcceptLessonsOnlyWhileDraftOrPublished(t *testing.T) {
	tests := []struct {
		status string
		want   bool
	}{
		{status: CourseStatusDraft, want: true},
		{status: CourseStatusPublished, want: true},
		{status: CourseStatusArchived, want: false},
		{status: "unknown", want: false},
	}
	for _, test := range tests {
		course := Course{Status: test.status}
		if got := course.CanAcceptLessons(); got != test.want {
			t.Errorf("Course{Status:%q}.CanAcceptLessons() = %v, want %v", test.status, got, test.want)
		}
	}
}

func TestLessonVersionLifecycleRules(t *testing.T) {
	tests := []struct {
		status     string
		canEdit    bool
		canPublish bool
		canArchive bool
	}{
		{status: LessonVersionStatusDraft, canEdit: true, canPublish: true},
		{status: LessonVersionStatusPublished, canPublish: true, canArchive: true},
		{status: LessonVersionStatusArchived},
		{status: "unknown"},
	}
	for _, test := range tests {
		version := LessonVersion{Status: test.status}
		if version.CanEdit() != test.canEdit {
			t.Errorf("status %q: CanEdit() = %v, want %v", test.status, version.CanEdit(), test.canEdit)
		}
		if version.CanPublish() != test.canPublish {
			t.Errorf("status %q: CanPublish() = %v, want %v", test.status, version.CanPublish(), test.canPublish)
		}
		if version.CanArchive() != test.canArchive {
			t.Errorf("status %q: CanArchive() = %v, want %v", test.status, version.CanArchive(), test.canArchive)
		}
	}
}

func TestValidateCategoryTitleMatchesCurrentLimit(t *testing.T) {
	if err := ValidateCategoryTitle("  Основные курсы  "); err != nil {
		t.Fatalf("valid category title: %v", err)
	}
	if err := ValidateCategoryTitle(""); !errors.Is(err, ErrInvalidContent) {
		t.Fatalf("empty category title error = %v, want ErrInvalidContent", err)
	}
	if err := ValidateCategoryTitle(string(make([]byte, MaxCategoryTitleBytes+1))); !errors.Is(err, ErrInvalidContent) {
		t.Fatalf("oversized category title error = %v, want ErrInvalidContent", err)
	}
}

func TestValidateQuestionAcceptsExistingAnswerTypes(t *testing.T) {
	tests := []struct {
		name     string
		question CreateQuestionParams
	}{
		{
			name: "text",
			question: CreateQuestionParams{
				LessonVersionID: 1, QuestionNumber: 1,
				Prompt: "Question", ExpectedAnswer: "Answer", AnswerType: AnswerTypeText,
			},
		},
		{
			name: "single choice",
			question: CreateQuestionParams{
				LessonVersionID: 1, QuestionNumber: 1,
				Prompt: "Question", AnswerType: AnswerTypeSingleChoice,
				Options: []QuestionOptionInput{
					{Key: "A", Text: "First", IsCorrect: true},
					{Key: "B", Text: "Second"},
				},
			},
		},
		{
			name: "multiple choice with one correct option remains accepted by existing authoring rules",
			question: CreateQuestionParams{
				LessonVersionID: 1, QuestionNumber: 1,
				Prompt: "Question", AnswerType: AnswerTypeMultipleChoice,
				Options: []QuestionOptionInput{
					{Key: "A", Text: "First", IsCorrect: true},
					{Key: "B", Text: "Second"},
				},
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := test.question.Validate(); err != nil {
				t.Fatalf("Validate() returned an error: %v", err)
			}
		})
	}
}

func TestValidateQuestionRejectsInvalidChoiceAndDuplicateKeys(t *testing.T) {
	tests := []struct {
		name     string
		question CreateQuestionParams
	}{
		{
			name: "single choice without exactly one correct option",
			question: CreateQuestionParams{
				LessonVersionID: 1, QuestionNumber: 1, Prompt: "Question",
				AnswerType: AnswerTypeSingleChoice,
				Options: []QuestionOptionInput{
					{Key: "A", Text: "First"},
					{Key: "B", Text: "Second"},
				},
			},
		},
		{
			name: "duplicate option key",
			question: CreateQuestionParams{
				LessonVersionID: 1, QuestionNumber: 1, Prompt: "Question",
				AnswerType: AnswerTypeSingleChoice,
				Options: []QuestionOptionInput{
					{Key: "A", Text: "First", IsCorrect: true},
					{Key: "A", Text: "Second"},
				},
			},
		},
		{
			name: "text question without expected answer",
			question: CreateQuestionParams{
				LessonVersionID: 1, QuestionNumber: 1, Prompt: "Question",
				AnswerType: AnswerTypeText,
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := test.question.Validate(); !errors.Is(err, ErrInvalidContent) {
				t.Fatalf("Validate() error = %v, want ErrInvalidContent", err)
			}
		})
	}
}

func TestValidateImportedLessonChecksNumberUniquenessAndBounds(t *testing.T) {
	content := ImportedLessonContent{
		Title: "Lesson",
		Questions: []ImportDraftQuestionParams{
			{
				Number: 1, Prompt: "Question 1", AnswerType: AnswerTypeText,
				ExpectedAnswer: "Answer",
			},
		},
	}
	if err := content.Validate(); err != nil {
		t.Fatalf("valid imported lesson: %v", err)
	}

	content.Questions = append(content.Questions, content.Questions[0])
	if err := content.Validate(); !errors.Is(err, ErrInvalidContent) {
		t.Fatalf("duplicate question number error = %v, want ErrInvalidContent", err)
	}
}

func TestValidateImportedMultipleChoicePreservesServicePolicy(t *testing.T) {
	question := ImportDraftQuestionParams{
		Number: 1, Prompt: "Question", AnswerType: AnswerTypeMultipleChoice,
		Options: []ImportDraftOptionInput{
			{Text: "First", IsCorrect: true},
			{Text: "Second"},
		},
	}
	if err := question.Validate(); err != nil {
		t.Fatalf("existing authoring service accepts one correct multi-choice option: %v", err)
	}
}
