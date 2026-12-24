package application

import (
	"errors"
	"testing"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/domain"
)

func TestValidateLearningSubmissionUsesExactLearnerSafeOptions(t *testing.T) {
	tests := []struct {
		name     string
		question domain.LearningQuestion
		command  domain.AnswerSubmission
		wantErr  error
	}{
		{
			name:     "text question",
			question: domain.LearningQuestion{ID: 10, AnswerType: "text"},
			command:  domain.AnswerSubmission{StudentID: 1, EnrollmentID: 2, QuestionID: 10, AnswerText: " answer "},
		},
		{
			name:     "single choice",
			question: domain.LearningQuestion{ID: 10, AnswerType: "single_choice", Options: []domain.LearningQuestionOption{{ID: 20}, {ID: 21}}},
			command:  domain.AnswerSubmission{StudentID: 1, EnrollmentID: 2, QuestionID: 10, SelectedOptionIDs: []int64{21}},
		},
		{
			name:     "multiple choice",
			question: domain.LearningQuestion{ID: 10, AnswerType: "multiple_choice", Options: []domain.LearningQuestionOption{{ID: 20}, {ID: 21}}},
			command:  domain.AnswerSubmission{StudentID: 1, EnrollmentID: 2, QuestionID: 10, SelectedOptionIDs: []int64{20, 21}},
		},
		{
			name:     "text empty",
			question: domain.LearningQuestion{ID: 10, AnswerType: "text"},
			command:  domain.AnswerSubmission{StudentID: 1, EnrollmentID: 2, QuestionID: 10, AnswerText: "  "},
			wantErr:  domain.ErrInvalidInput,
		},
		{
			name:     "foreign option",
			question: domain.LearningQuestion{ID: 10, AnswerType: "single_choice", Options: []domain.LearningQuestionOption{{ID: 20}}},
			command:  domain.AnswerSubmission{StudentID: 1, EnrollmentID: 2, QuestionID: 10, SelectedOptionIDs: []int64{99}},
			wantErr:  domain.ErrInvalidInput,
		},
		{
			name:     "duplicate options",
			question: domain.LearningQuestion{ID: 10, AnswerType: "multiple_choice", Options: []domain.LearningQuestionOption{{ID: 20}}},
			command:  domain.AnswerSubmission{StudentID: 1, EnrollmentID: 2, QuestionID: 10, SelectedOptionIDs: []int64{20, 20}},
			wantErr:  domain.ErrInvalidInput,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := validateLearningSubmission(test.question, test.command)
			if test.wantErr != nil {
				if !errors.Is(err, test.wantErr) {
					t.Fatalf("error = %v, want %v", err, test.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected validation error: %v", err)
			}
		})
	}
}
