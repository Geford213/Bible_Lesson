package api

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/domain"
)

func TestLearnerAttemptProjectionOmitsWorkerAndReviewerMetadata(t *testing.T) {
	provider, model, errorCode := "private-provider", "private-model", "internal-timeout"
	reviewerName := "private reviewer"
	reviewerID := int64(9001)
	duration := int32(250)
	result := "partial"
	note := "Study this text"
	created := time.Now().UTC()
	source := domain.AnswerAttempt{
		ID: 1, AnswerID: 2, SubmittedAnswer: "my answer", ProcessingStatus: "completed",
		EvaluationResult: &result, Provider: &provider, Model: &model, ErrorCode: &errorCode,
		DurationMS: &duration, ReviewerStaffID: &reviewerID, ReviewerDisplayName: &reviewerName,
		CreatedAt: created,
	}
	mapped := mapAnswerAttempt(&source)
	encoded, err := json.Marshal(mapped)
	if err != nil {
		t.Fatal(err)
	}
	payload := string(encoded)
	for _, forbidden := range []string{"private-provider", "private-model", "internal-timeout", "private reviewer", "reviewer_staff_id", "duration_ms", "error_code"} {
		if strings.Contains(payload, forbidden) {
			t.Fatalf("learner response leaked %q: %s", forbidden, payload)
		}
	}

	state := mapNavigationState(domain.NavigationState{
		Question: domain.LearningQuestion{ID: 3, Note: &note, Options: []domain.LearningQuestionOption{{ID: 4, Key: "a", Text: "Option"}}},
	})
	if state.Question.Note == nil || *state.Question.Note != note || len(state.Question.Options) != 1 {
		t.Fatalf("question note/options were not mapped: %+v", state.Question)
	}
}
