package main

import (
	"context"
	"time"

	legacyDomain "github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	learningapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/api"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/service"
)

// StartLessonForCourse moves the entire learner lesson start path to Learning.
// The legacy ActiveCourse call is retained only as a compatibility projection
// check; all enrollment/position writes are performed inside Learning's UoW.
func (adapter *productionLearningAdapter) StartLessonForCourse(
	ctx context.Context,
	studentID, courseRunID, courseID, lessonID int64,
) (legacyDomain.Progress, error) {
	if adapter == nil || adapter.LearningService == nil || adapter.module == nil || adapter.studentLearning == nil {
		return legacyDomain.Progress{}, legacyDomain.ErrInvalidState
	}
	opened, err := adapter.module.GetOpenableCourseRunLesson(ctx, learningapi.OpenCourseRunLessonCommand{
		StudentID: studentID, CourseRunID: courseRunID, LessonID: lessonID,
	})
	if err != nil {
		return legacyDomain.Progress{}, mapLearningAPIError(err)
	}
	if opened.LessonID != lessonID {
		return legacyDomain.Progress{}, legacyDomain.ErrInvalidState
	}
	active, err := adapter.LearningService.ActiveCourse(ctx, studentID)
	if err != nil {
		return legacyDomain.Progress{}, err
	}
	if active.Enrollment.ID != courseRunID || active.Enrollment.CourseID != courseID ||
		active.Enrollment.Status != "in_progress" {
		return legacyDomain.Progress{}, legacyDomain.ErrInvalidState
	}
	enrollment, err := adapter.studentLearning.StartLesson(ctx, learningapi.StartLessonCommand{
		StudentID: studentID, CourseRunID: courseRunID, LessonID: lessonID,
	})
	if err != nil {
		return legacyDomain.Progress{}, mapLearningAPIError(err)
	}
	if enrollment.ID <= 0 || enrollment.StudentID != studentID ||
		enrollment.LessonID != lessonID || enrollment.CourseEnrollmentID == nil ||
		*enrollment.CourseEnrollmentID != courseRunID {
		return legacyDomain.Progress{}, legacyDomain.ErrInvalidState
	}
	progress, err := adapter.studentLearning.GetProgress(ctx, studentID, enrollment.ID)
	if err != nil {
		return legacyDomain.Progress{}, mapLearningAPIError(err)
	}
	return mapLearningProgressToLegacy(progress), nil
}

func (adapter *productionLearningAdapter) GetProgress(
	ctx context.Context,
	studentID, enrollmentID int64,
) (legacyDomain.Progress, error) {
	if adapter == nil || adapter.studentLearning == nil {
		return legacyDomain.Progress{}, legacyDomain.ErrInvalidState
	}
	progress, err := adapter.studentLearning.GetProgress(ctx, studentID, enrollmentID)
	if err != nil {
		return legacyDomain.Progress{}, mapLearningAPIError(err)
	}
	return mapLearningProgressToLegacy(progress), nil
}

func (adapter *productionLearningAdapter) ListLessonQuestions(
	ctx context.Context,
	studentID, enrollmentID int64,
) (service.LessonQuestionsState, error) {
	if adapter == nil || adapter.studentLearning == nil {
		return service.LessonQuestionsState{}, legacyDomain.ErrInvalidState
	}
	state, err := adapter.studentLearning.ListLessonQuestions(ctx, studentID, enrollmentID)
	if err != nil {
		return service.LessonQuestionsState{}, mapLearningAPIError(err)
	}
	result := service.LessonQuestionsState{
		Progress:          mapLearningProgressToLegacy(state.Progress),
		LessonDescription: cloneLegacyLearningString(state.LessonDescription),
		Questions:         make([]service.NavigationState, 0, len(state.Questions)),
	}
	for _, question := range state.Questions {
		result.Questions = append(result.Questions, mapLearningNavigationToLegacy(question))
	}
	return result, nil
}

func (adapter *productionLearningAdapter) SubmitAnswer(
	ctx context.Context,
	command legacyDomain.AnswerSubmission,
) (service.SubmissionResult, error) {
	if adapter == nil || adapter.studentLearning == nil {
		return service.SubmissionResult{}, legacyDomain.ErrInvalidState
	}
	result, err := adapter.studentLearning.SubmitAnswer(ctx, learningapi.AnswerSubmission{
		StudentID: command.StudentID, EnrollmentID: command.EnrollmentID,
		QuestionID: command.QuestionID, AnswerText: command.AnswerText,
		SelectedOptionIDs: append([]int64(nil), command.SelectedOptionIDs...),
		IdempotencyKey:    command.IdempotencyKey,
	})
	if err != nil {
		return service.SubmissionResult{}, mapLearningAPIError(err)
	}
	return service.SubmissionResult{
		Answer:   mapLearningSavedAnswerToLegacy(result.Answer),
		Progress: mapLearningProgressToLegacy(result.Progress),
	}, nil
}

func (adapter *productionLearningAdapter) OpenQuestion(
	ctx context.Context,
	studentID, enrollmentID, questionID int64,
) (service.NavigationState, error) {
	if adapter == nil || adapter.studentLearning == nil {
		return service.NavigationState{}, legacyDomain.ErrInvalidState
	}
	state, err := adapter.studentLearning.OpenQuestion(ctx, studentID, enrollmentID, questionID)
	if err != nil {
		return adapter.mapLearningNavigationWithLegacyReviews(ctx, studentID, enrollmentID, state), mapLearningAPIError(err)
	}
	return adapter.mapLearningNavigationWithLegacyReviews(ctx, studentID, enrollmentID, state), nil
}

func (adapter *productionLearningAdapter) CurrentQuestion(
	ctx context.Context,
	studentID int64,
) (service.NavigationState, error) {
	if adapter == nil || adapter.studentLearning == nil {
		return service.NavigationState{}, legacyDomain.ErrInvalidState
	}
	state, err := adapter.studentLearning.CurrentQuestion(ctx, studentID)
	if err != nil {
		return adapter.mapLearningNavigationWithLegacyReviews(ctx, studentID, state.Progress.Enrollment.ID, state), mapLearningAPIError(err)
	}
	return adapter.mapLearningNavigationWithLegacyReviews(ctx, studentID, state.Progress.Enrollment.ID, state), nil
}

func (adapter *productionLearningAdapter) FirstQuestion(
	ctx context.Context,
	studentID, enrollmentID int64,
) (service.NavigationState, error) {
	if adapter == nil || adapter.studentLearning == nil {
		return service.NavigationState{}, legacyDomain.ErrInvalidState
	}
	state, err := adapter.studentLearning.FirstQuestion(ctx, studentID, enrollmentID)
	if err != nil {
		return adapter.mapLearningNavigationWithLegacyReviews(ctx, studentID, enrollmentID, state), mapLearningAPIError(err)
	}
	return adapter.mapLearningNavigationWithLegacyReviews(ctx, studentID, enrollmentID, state), nil
}

func (adapter *productionLearningAdapter) OpenCurrentQuestion(
	ctx context.Context,
	studentID, enrollmentID, expectedQuestionID int64,
) (service.NavigationState, error) {
	if adapter == nil || adapter.studentLearning == nil {
		return service.NavigationState{}, legacyDomain.ErrInvalidState
	}
	state, err := adapter.studentLearning.OpenCurrentQuestion(ctx, studentID, enrollmentID, expectedQuestionID)
	if err != nil {
		return adapter.mapLearningNavigationWithLegacyReviews(ctx, studentID, enrollmentID, state), mapLearningAPIError(err)
	}
	return adapter.mapLearningNavigationWithLegacyReviews(ctx, studentID, enrollmentID, state), nil
}

func (adapter *productionLearningAdapter) NextQuestion(
	ctx context.Context,
	studentID, enrollmentID int64,
) (service.NavigationState, error) {
	return adapter.navigateLearning(ctx, studentID, enrollmentID, 0, 1)
}

func (adapter *productionLearningAdapter) PreviousQuestion(
	ctx context.Context,
	studentID, enrollmentID int64,
) (service.NavigationState, error) {
	return adapter.navigateLearning(ctx, studentID, enrollmentID, 0, -1)
}

func (adapter *productionLearningAdapter) NavigateQuestion(
	ctx context.Context,
	studentID, enrollmentID, expectedQuestionID int64,
	step int,
) (service.NavigationState, error) {
	return adapter.navigateLearning(ctx, studentID, enrollmentID, expectedQuestionID, step)
}

func (adapter *productionLearningAdapter) navigateLearning(
	ctx context.Context,
	studentID, enrollmentID, expectedQuestionID int64,
	step int,
) (service.NavigationState, error) {
	if adapter == nil || adapter.studentLearning == nil {
		return service.NavigationState{}, legacyDomain.ErrInvalidState
	}
	state, err := adapter.studentLearning.NavigateQuestion(ctx, studentID, enrollmentID, expectedQuestionID, step)
	if err != nil {
		return adapter.mapLearningNavigationWithLegacyReviews(ctx, studentID, enrollmentID, state), mapLearningAPIError(err)
	}
	return adapter.mapLearningNavigationWithLegacyReviews(ctx, studentID, enrollmentID, state), nil
}

func (adapter *productionLearningAdapter) ListAttemptHistory(
	ctx context.Context,
	studentID, enrollmentID, questionID int64,
) ([]legacyDomain.AnswerAttempt, error) {
	if adapter == nil || adapter.studentLearning == nil {
		return nil, legacyDomain.ErrInvalidState
	}
	attempts, err := adapter.studentLearning.ListAttemptHistory(ctx, studentID, enrollmentID, questionID)
	if err != nil {
		return nil, mapLearningAPIError(err)
	}
	result := make([]legacyDomain.AnswerAttempt, 0, len(attempts))
	for _, attempt := range attempts {
		result = append(result, mapLearningAttemptToLegacy(attempt))
	}
	return result, nil
}

// These worker methods remain an in-process boundary; no learner route receives
// the system-pool capability or the internal processing API.
func (adapter *productionLearningAdapter) MarkAttemptRunning(ctx context.Context, attemptID int64) error {
	if adapter == nil || adapter.answerProcessing == nil {
		return legacyDomain.ErrInvalidState
	}
	return mapLearningAPIError(adapter.answerProcessing.MarkAttemptRunning(ctx, attemptID))
}

func (adapter *productionLearningAdapter) CompleteEvaluation(
	ctx context.Context,
	params legacyDomain.EvaluationParams,
) error {
	if adapter == nil || adapter.answerProcessing == nil {
		return legacyDomain.ErrInvalidState
	}
	return mapLearningAPIError(adapter.answerProcessing.CompleteEvaluation(ctx, learningapi.CompleteAnswerEvaluationCommand{
		AttemptID: params.AttemptID, Result: params.Result, Explanation: cloneLegacyLearningString(params.Explanation),
		MissingPoints: append([]string(nil), params.MissingPoints...), Provider: params.Provider,
		Model: params.Model, DurationMS: params.Duration.Milliseconds(),
	}))
}

func (adapter *productionLearningAdapter) FailAttempt(
	ctx context.Context,
	params legacyDomain.AttemptFailureParams,
) error {
	if adapter == nil || adapter.answerProcessing == nil {
		return legacyDomain.ErrInvalidState
	}
	return mapLearningAPIError(adapter.answerProcessing.FailAttempt(ctx, learningapi.FailAnswerAttemptCommand{
		AttemptID: params.AttemptID, Provider: params.Provider, Model: params.Model,
		ErrorCode: params.ErrorCode, DurationMS: params.Duration.Milliseconds(),
	}))
}

func (adapter *productionLearningAdapter) mapLearningNavigationWithLegacyReviews(
	ctx context.Context,
	studentID, enrollmentID int64,
	source learningapi.NavigationState,
) service.NavigationState {
	result := mapLearningNavigationToLegacy(source)
	if result.LatestAttempt == nil || adapter == nil || adapter.LearningService == nil ||
		studentID <= 0 || enrollmentID <= 0 || result.Question.ID <= 0 {
		return result
	}
	// Review ownership moves to Mentorship in the next stage. For this single
	// requested question, reusing the legacy projection preserves review metadata;
	// bulk lesson lists intentionally avoid this path because OpenQuestion also
	// persists a question position.
	legacyState, err := adapter.LearningService.OpenQuestion(
		ctx, studentID, enrollmentID, result.Question.ID,
	)
	if err != nil || legacyState.LatestAttempt == nil ||
		legacyState.LatestAttempt.ID != result.LatestAttempt.ID {
		return result
	}
	result.LatestAttempt.ReviewDecision = cloneLegacyLearningString(legacyState.LatestAttempt.ReviewDecision)
	result.LatestAttempt.ReviewFeedback = cloneLegacyLearningString(legacyState.LatestAttempt.ReviewFeedback)
	result.LatestAttempt.ReviewedAt = cloneLegacyLearningTime(legacyState.LatestAttempt.ReviewedAt)
	return result
}

func mapLearningProgressToLegacy(source learningapi.LessonProgress) legacyDomain.Progress {
	return legacyDomain.Progress{
		Enrollment: legacyDomain.Enrollment{
			ID: source.Enrollment.ID, StudentID: source.Enrollment.StudentID,
			LessonID: source.Enrollment.LessonID, LessonVersionID: source.Enrollment.LessonVersionID,
			CourseEnrollmentID: cloneLegacyLearningInt64(source.Enrollment.CourseEnrollmentID),
			Mode:               source.Enrollment.Mode, CurrentQuestionID: cloneLegacyLearningInt64(source.Enrollment.CurrentQuestionID),
			Status: source.Enrollment.Status, StartedAt: cloneLegacyLearningTime(source.Enrollment.StartedAt),
			CompletedAt:    cloneLegacyLearningTime(source.Enrollment.CompletedAt),
			LastActivityAt: cloneLegacyLearningTime(source.Enrollment.LastActivityAt),
			CreatedAt:      source.Enrollment.CreatedAt, UpdatedAt: source.Enrollment.UpdatedAt,
		},
		AnsweredQuestions: source.AnsweredQuestions, TotalQuestions: source.TotalQuestions,
		RemainingQuestions: source.RemainingQuestions, IsComplete: source.IsComplete,
		FirstQuestionID:    cloneLegacyLearningInt64(source.FirstQuestionID),
		PreviousQuestionID: cloneLegacyLearningInt64(source.PreviousQuestionID),
		NextQuestionID:     cloneLegacyLearningInt64(source.NextQuestionID),
	}
}

func mapLearningSavedAnswerToLegacy(source learningapi.SavedAnswer) legacyDomain.SavedAnswer {
	return legacyDomain.SavedAnswer{
		AnswerID: source.AnswerID, AttemptID: source.AttemptID, AnswerText: source.AnswerText,
		SelectedOptionIDs: append([]int64(nil), source.SelectedOptionIDs...),
		ProcessingStatus:  source.ProcessingStatus, Replayed: source.Replayed, UpdatedAt: source.UpdatedAt,
	}
}

func mapLearningAttemptToLegacy(source learningapi.AnswerAttempt) legacyDomain.AnswerAttempt {
	return legacyDomain.AnswerAttempt{
		ID: source.ID, AnswerID: source.AnswerID, SubmittedAnswer: source.SubmittedAnswer,
		ProcessingStatus:  source.ProcessingStatus,
		EvaluationResult:  cloneLegacyLearningString(source.EvaluationResult),
		Explanation:       cloneLegacyLearningString(source.Explanation),
		MissingPoints:     append([]string(nil), source.MissingPoints...),
		ReviewDecision:    cloneLegacyLearningString(source.ReviewDecision),
		ReviewFeedback:    cloneLegacyLearningString(source.ReviewFeedback),
		ReviewedAt:        cloneLegacyLearningTime(source.ReviewedAt),
		SelectedOptionIDs: append([]int64(nil), source.SelectedOptionIDs...),
		CreatedAt:         source.CreatedAt, CompletedAt: cloneLegacyLearningTime(source.CompletedAt),
	}
}

func mapLearningNavigationToLegacy(source learningapi.NavigationState) service.NavigationState {
	options := make([]legacyDomain.QuestionOption, 0, len(source.Question.Options))
	for _, option := range source.Question.Options {
		// IsCorrect deliberately stays false: correctness is not in the public DTO.
		options = append(options, legacyDomain.QuestionOption{ID: option.ID, Key: option.Key, Text: option.Text})
	}
	passages := make([]legacyDomain.BiblePassage, 0, len(source.Question.BiblePassages))
	for _, passage := range source.Question.BiblePassages {
		passages = append(passages, legacyDomain.BiblePassage{
			ID: passage.ID, BookName: passage.BookName, Chapter: passage.Chapter,
			StartVerse: passage.StartVerse, EndVerse: passage.EndVerse,
			TranslationName: cloneLegacyLearningString(passage.TranslationName),
			PassageText:     cloneLegacyLearningString(passage.PassageText),
			SourceNote:      cloneLegacyLearningString(passage.SourceNote),
		})
	}
	question := legacyDomain.LessonQuestion{
		ID: source.Question.ID, LessonVersionID: source.Question.LessonVersionID,
		QuestionNumber: source.Question.QuestionNumber, Prompt: source.Question.Prompt,
		AnswerType: source.Question.AnswerType, Note: cloneLegacyLearningString(source.Question.Note),
		Options: options, BiblePassages: passages,
		CreatedAt: source.Question.CreatedAt, UpdatedAt: source.Question.UpdatedAt,
	}
	var saved *legacyDomain.SavedAnswer
	if source.SavedAnswer != nil {
		value := mapLearningSavedAnswerToLegacy(*source.SavedAnswer)
		saved = &value
	}
	var latest *legacyDomain.AnswerAttempt
	if source.LatestAttempt != nil {
		value := mapLearningAttemptToLegacy(*source.LatestAttempt)
		latest = &value
	}
	return service.NavigationState{
		Question: question, SavedAnswer: saved, LatestAttempt: latest,
		Progress: mapLearningProgressToLegacy(source.Progress), StaleCallback: source.StaleCallback,
	}
}

// Keep this assertion alongside the production adapter so accidental removal
// of one of the learner transport operations fails at compile time.
var _ interface {
	CurrentQuestion(context.Context, int64) (service.NavigationState, error)
	FirstQuestion(context.Context, int64, int64) (service.NavigationState, error)
	OpenCurrentQuestion(context.Context, int64, int64, int64) (service.NavigationState, error)
	NavigateQuestion(context.Context, int64, int64, int64, int) (service.NavigationState, error)
	ListAttemptHistory(context.Context, int64, int64, int64) ([]legacyDomain.AnswerAttempt, error)
	MarkAttemptRunning(context.Context, int64) error
	CompleteEvaluation(context.Context, legacyDomain.EvaluationParams) error
	FailAttempt(context.Context, legacyDomain.AttemptFailureParams) error
} = (*productionLearningAdapter)(nil)

func cloneLegacyLearningString(value *string) *string {
	if value == nil {
		return nil
	}
	copyValue := *value
	return &copyValue
}

func cloneLegacyLearningInt64(value *int64) *int64 {
	if value == nil {
		return nil
	}
	copyValue := *value
	return &copyValue
}

func cloneLegacyLearningTime(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	copyValue := *value
	return &copyValue
}
