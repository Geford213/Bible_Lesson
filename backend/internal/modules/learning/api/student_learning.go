package api

import (
	"context"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/application"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/domain"
)

// StartLessonCommand requests an enrollment for an exact lesson in a stored course-run snapshot.
type StartLessonCommand struct {
	StudentID   int64
	CourseRunID int64
	LessonID    int64
}

// LessonEnrollment is Learning's stable public enrollment projection.
type LessonEnrollment struct {
	ID                 int64      `json:"id"`
	StudentID          int64      `json:"student_id"`
	LessonID           int64      `json:"lesson_id"`
	LessonVersionID    int64      `json:"lesson_version_id"`
	CourseEnrollmentID *int64     `json:"course_enrollment_id,omitempty"`
	Mode               string     `json:"mode"`
	CurrentQuestionID  *int64     `json:"current_question_id,omitempty"`
	Status             string     `json:"status"`
	StartedAt          *time.Time `json:"started_at,omitempty"`
	CompletedAt        *time.Time `json:"completed_at,omitempty"`
	LastActivityAt     *time.Time `json:"last_activity_at,omitempty"`
	CreatedAt          time.Time  `json:"created_at"`
	UpdatedAt          time.Time  `json:"updated_at"`
}

// LessonProgress is the stable public progress projection.
type LessonProgress struct {
	Enrollment         LessonEnrollment `json:"enrollment"`
	AnsweredQuestions  int              `json:"answered_questions"`
	TotalQuestions     int              `json:"total_questions"`
	RemainingQuestions int              `json:"remaining_questions"`
	IsComplete         bool             `json:"is_complete"`
	FirstQuestionID    *int64           `json:"first_question_id,omitempty"`
	PreviousQuestionID *int64           `json:"previous_question_id,omitempty"`
	NextQuestionID     *int64           `json:"next_question_id,omitempty"`
}

// AnswerSubmission contains only the data supplied by the learner.
type AnswerSubmission struct {
	StudentID         int64   `json:"student_id"`
	EnrollmentID      int64   `json:"enrollment_id"`
	QuestionID        int64   `json:"question_id"`
	AnswerText        string  `json:"answer_text"`
	SelectedOptionIDs []int64 `json:"selected_option_ids"`
	IdempotencyKey    string  `json:"idempotency_key,omitempty"`
}

// SavedAnswer is the current learner answer projection.
type SavedAnswer struct {
	AnswerID          int64     `json:"answer_id"`
	AttemptID         int64     `json:"attempt_id,omitempty"`
	AnswerText        string    `json:"answer_text"`
	SelectedOptionIDs []int64   `json:"selected_option_ids"`
	ProcessingStatus  string    `json:"processing_status"`
	Replayed          bool      `json:"replayed,omitempty"`
	UpdatedAt         time.Time `json:"updated_at"`
}

// AnswerAttempt exposes the evaluation and review result for a learner's own attempt.
type AnswerAttempt struct {
	ID                int64      `json:"id"`
	AnswerID          int64      `json:"answer_id"`
	SubmittedAnswer   string     `json:"submitted_answer"`
	ProcessingStatus  string     `json:"processing_status"`
	EvaluationResult  *string    `json:"evaluation_result,omitempty"`
	Explanation       *string    `json:"explanation,omitempty"`
	MissingPoints     []string   `json:"missing_points"`
	ReviewDecision    *string    `json:"review_decision,omitempty"`
	ReviewFeedback    *string    `json:"review_feedback,omitempty"`
	ReviewedAt        *time.Time `json:"reviewed_at,omitempty"`
	SelectedOptionIDs []int64    `json:"selected_option_ids"`
	CreatedAt         time.Time  `json:"created_at"`
	CompletedAt       *time.Time `json:"completed_at,omitempty"`
}

// LessonQuestionOption is learner-safe; correctness is intentionally absent.
type LessonQuestionOption struct {
	ID   int64  `json:"id"`
	Key  string `json:"key"`
	Text string `json:"text"`
}

// LessonBiblePassage is the public Scripture passage projection attached to a question.
type LessonBiblePassage struct {
	ID              int64   `json:"id"`
	BookName        string  `json:"book_name"`
	Chapter         int     `json:"chapter"`
	StartVerse      int     `json:"start_verse"`
	EndVerse        int     `json:"end_verse"`
	TranslationName *string `json:"translation_name,omitempty"`
	PassageText     *string `json:"passage_text,omitempty"`
	SourceNote      *string `json:"source_note,omitempty"`
}

// LessonQuestion contains only content safe for the learner-facing view.
type LessonQuestion struct {
	ID              int64                  `json:"id"`
	LessonVersionID int64                  `json:"lesson_version_id"`
	QuestionNumber  int                    `json:"question_number"`
	Prompt          string                 `json:"prompt"`
	AnswerType      string                 `json:"answer_type"`
	Note            *string                `json:"note,omitempty"`
	Options         []LessonQuestionOption `json:"options"`
	BiblePassages   []LessonBiblePassage   `json:"bible_passages"`
	CreatedAt       time.Time              `json:"created_at"`
	UpdatedAt       time.Time              `json:"updated_at"`
}

// NavigationState contains the current learner question, saved answer and last attempt.
type NavigationState struct {
	Question      LessonQuestion `json:"question"`
	SavedAnswer   *SavedAnswer   `json:"saved_answer,omitempty"`
	LatestAttempt *AnswerAttempt `json:"latest_attempt,omitempty"`
	Progress      LessonProgress `json:"progress"`
	StaleCallback bool           `json:"stale_callback,omitempty"`
}

// LessonQuestionsState is the complete learner-facing question list for one exact lesson version.
type LessonQuestionsState struct {
	Progress          LessonProgress    `json:"progress"`
	LessonDescription *string           `json:"lesson_description,omitempty"`
	Questions         []NavigationState `json:"questions"`
}

type SubmissionResult struct {
	Answer   SavedAnswer    `json:"answer"`
	Progress LessonProgress `json:"progress"`
}

// StudentLearning is the stable module contract for learner-owned lesson progress.
// No Learning Domain or persistence adapter types cross this boundary.
type StudentLearning interface {
	StartLesson(context.Context, StartLessonCommand) (LessonEnrollment, error)
	GetProgress(context.Context, int64, int64) (LessonProgress, error)
	SubmitAnswer(context.Context, AnswerSubmission) (SubmissionResult, error)
	GetNavigationState(context.Context, int64, int64, int64) (NavigationState, error)
	CurrentQuestion(context.Context, int64) (NavigationState, error)
	FirstQuestion(context.Context, int64, int64) (NavigationState, error)
	OpenQuestion(context.Context, int64, int64, int64) (NavigationState, error)
	OpenCurrentQuestion(context.Context, int64, int64, int64) (NavigationState, error)
	NextQuestion(context.Context, int64, int64) (NavigationState, error)
	PreviousQuestion(context.Context, int64, int64) (NavigationState, error)
	NavigateQuestion(context.Context, int64, int64, int64, int) (NavigationState, error)
	ListLessonQuestions(context.Context, int64, int64) (LessonQuestionsState, error)
	ListAttemptHistory(context.Context, int64, int64, int64) ([]AnswerAttempt, error)
}

type studentLearningFacade struct {
	useCases *application.StudentLearningService
}

func NewStudentLearning(useCases *application.StudentLearningService) StudentLearning {
	if useCases == nil {
		return nil
	}
	return &studentLearningFacade{useCases: useCases}
}

func (facade *studentLearningFacade) StartLesson(
	ctx context.Context,
	command StartLessonCommand,
) (LessonEnrollment, error) {
	if facade == nil || facade.useCases == nil {
		return LessonEnrollment{}, ErrInvalidState
	}
	studentID, err := domain.NewStudentID(command.StudentID)
	if err != nil {
		return LessonEnrollment{}, mapError(err)
	}
	runID, err := domain.NewCourseRunID(command.CourseRunID)
	if err != nil {
		return LessonEnrollment{}, mapError(err)
	}
	lessonID, err := domain.NewLessonID(command.LessonID)
	if err != nil {
		return LessonEnrollment{}, mapError(err)
	}
	enrollment, err := facade.useCases.StartLesson(ctx, application.StartLessonCommand{
		StudentID: studentID, CourseRunID: runID, LessonID: lessonID,
	})
	if err != nil {
		return LessonEnrollment{}, mapError(err)
	}
	return mapLessonEnrollment(enrollment), nil
}

func (facade *studentLearningFacade) GetProgress(
	ctx context.Context,
	studentID, enrollmentID int64,
) (LessonProgress, error) {
	if facade == nil || facade.useCases == nil {
		return LessonProgress{}, ErrInvalidState
	}
	typedStudentID, err := domain.NewStudentID(studentID)
	if err != nil {
		return LessonProgress{}, mapError(err)
	}
	progress, err := facade.useCases.GetProgress(ctx, typedStudentID, enrollmentID)
	if err != nil {
		return LessonProgress{}, mapError(err)
	}
	return mapLessonProgress(progress), nil
}

func (facade *studentLearningFacade) SubmitAnswer(
	ctx context.Context,
	command AnswerSubmission,
) (SubmissionResult, error) {
	if facade == nil || facade.useCases == nil {
		return SubmissionResult{}, ErrInvalidState
	}
	if _, err := domain.NewStudentID(command.StudentID); err != nil {
		return SubmissionResult{}, mapError(err)
	}
	result, err := facade.useCases.SubmitAnswer(ctx, domain.AnswerSubmission{
		StudentID: command.StudentID, EnrollmentID: command.EnrollmentID,
		QuestionID: command.QuestionID, AnswerText: command.AnswerText,
		SelectedOptionIDs: append([]int64(nil), command.SelectedOptionIDs...),
		IdempotencyKey:    command.IdempotencyKey,
	})
	if err != nil {
		return SubmissionResult{}, mapError(err)
	}
	return SubmissionResult{
		Answer: mapSavedAnswer(result.Answer), Progress: mapLessonProgress(result.Progress),
	}, nil
}

func (facade *studentLearningFacade) GetNavigationState(
	ctx context.Context,
	studentID, enrollmentID, questionID int64,
) (NavigationState, error) {
	if facade == nil || facade.useCases == nil {
		return NavigationState{}, ErrInvalidState
	}
	typedStudentID, err := domain.NewStudentID(studentID)
	if err != nil {
		return NavigationState{}, mapError(err)
	}
	state, err := facade.useCases.GetNavigationState(ctx, typedStudentID, enrollmentID, questionID)
	if err != nil {
		return NavigationState{}, mapError(err)
	}
	return mapNavigationState(state), nil
}

func (facade *studentLearningFacade) CurrentQuestion(
	ctx context.Context,
	studentID int64,
) (NavigationState, error) {
	if facade == nil || facade.useCases == nil {
		return NavigationState{}, ErrInvalidState
	}
	typedStudentID, err := domain.NewStudentID(studentID)
	if err != nil {
		return NavigationState{}, mapError(err)
	}
	state, err := facade.useCases.CurrentQuestion(ctx, typedStudentID)
	if err != nil {
		return NavigationState{}, mapError(err)
	}
	return mapNavigationState(state), nil
}

func (facade *studentLearningFacade) FirstQuestion(
	ctx context.Context,
	studentID, enrollmentID int64,
) (NavigationState, error) {
	if facade == nil || facade.useCases == nil {
		return NavigationState{}, ErrInvalidState
	}
	typedStudentID, err := domain.NewStudentID(studentID)
	if err != nil {
		return NavigationState{}, mapError(err)
	}
	state, err := facade.useCases.FirstQuestion(ctx, typedStudentID, enrollmentID)
	if err != nil {
		return NavigationState{}, mapError(err)
	}
	return mapNavigationState(state), nil
}

func (facade *studentLearningFacade) OpenQuestion(
	ctx context.Context,
	studentID, enrollmentID, questionID int64,
) (NavigationState, error) {
	if facade == nil || facade.useCases == nil {
		return NavigationState{}, ErrInvalidState
	}
	return facade.openWith(facade.useCases.OpenQuestion, ctx, studentID, enrollmentID, questionID)
}

func (facade *studentLearningFacade) OpenCurrentQuestion(
	ctx context.Context,
	studentID, enrollmentID, expectedQuestionID int64,
) (NavigationState, error) {
	if facade == nil || facade.useCases == nil {
		return NavigationState{}, ErrInvalidState
	}
	return facade.openWith(facade.useCases.OpenCurrentQuestion, ctx, studentID, enrollmentID, expectedQuestionID)
}

func (facade *studentLearningFacade) openWith(
	useCase func(context.Context, domain.StudentID, int64, int64) (domain.NavigationState, error),
	ctx context.Context,
	studentID, enrollmentID, questionID int64,
) (NavigationState, error) {
	typedStudentID, err := domain.NewStudentID(studentID)
	if err != nil {
		return NavigationState{}, mapError(err)
	}
	state, err := useCase(ctx, typedStudentID, enrollmentID, questionID)
	if err != nil {
		return mapNavigationState(state), mapError(err)
	}
	return mapNavigationState(state), nil
}

func (facade *studentLearningFacade) NextQuestion(
	ctx context.Context,
	studentID, enrollmentID int64,
) (NavigationState, error) {
	return facade.navigate(ctx, studentID, enrollmentID, 0, 1)
}

func (facade *studentLearningFacade) PreviousQuestion(
	ctx context.Context,
	studentID, enrollmentID int64,
) (NavigationState, error) {
	return facade.navigate(ctx, studentID, enrollmentID, 0, -1)
}

func (facade *studentLearningFacade) NavigateQuestion(
	ctx context.Context,
	studentID, enrollmentID, expectedQuestionID int64,
	step int,
) (NavigationState, error) {
	return facade.navigate(ctx, studentID, enrollmentID, expectedQuestionID, step)
}

func (facade *studentLearningFacade) navigate(
	ctx context.Context,
	studentID, enrollmentID, expectedQuestionID int64,
	step int,
) (NavigationState, error) {
	if facade == nil || facade.useCases == nil {
		return NavigationState{}, ErrInvalidState
	}
	typedStudentID, err := domain.NewStudentID(studentID)
	if err != nil {
		return NavigationState{}, mapError(err)
	}
	state, err := facade.useCases.NavigateQuestion(ctx, typedStudentID, enrollmentID, expectedQuestionID, step)
	if err != nil {
		return mapNavigationState(state), mapError(err)
	}
	return mapNavigationState(state), nil
}

func (facade *studentLearningFacade) ListAttemptHistory(
	ctx context.Context,
	studentID, enrollmentID, questionID int64,
) ([]AnswerAttempt, error) {
	if facade == nil || facade.useCases == nil {
		return nil, ErrInvalidState
	}
	typedStudentID, err := domain.NewStudentID(studentID)
	if err != nil {
		return nil, mapError(err)
	}
	attempts, err := facade.useCases.ListAttemptHistory(ctx, typedStudentID, enrollmentID, questionID)
	if err != nil {
		return nil, mapError(err)
	}
	result := make([]AnswerAttempt, 0, len(attempts))
	for i := range attempts {
		attempt := attempts[i]
		result = append(result, *mapAnswerAttempt(&attempt))
	}
	return result, nil
}

func (facade *studentLearningFacade) ListLessonQuestions(
	ctx context.Context,
	studentID, enrollmentID int64,
) (LessonQuestionsState, error) {
	if facade == nil || facade.useCases == nil {
		return LessonQuestionsState{}, ErrInvalidState
	}
	typedStudentID, err := domain.NewStudentID(studentID)
	if err != nil {
		return LessonQuestionsState{}, mapError(err)
	}
	result, err := facade.useCases.ListLessonQuestions(ctx, typedStudentID, enrollmentID)
	if err != nil {
		return LessonQuestionsState{}, mapError(err)
	}
	questions := make([]NavigationState, 0, len(result.Questions))
	for _, question := range result.Questions {
		questions = append(questions, mapNavigationState(question))
	}
	return LessonQuestionsState{
		Progress:          mapLessonProgress(result.Progress),
		LessonDescription: cloneLearningString(result.LessonDescription),
		Questions:         questions,
	}, nil
}

func mapLessonEnrollment(source domain.Enrollment) LessonEnrollment {
	return LessonEnrollment{
		ID: source.ID, StudentID: source.StudentID, LessonID: source.LessonID,
		LessonVersionID:    source.LessonVersionID,
		CourseEnrollmentID: cloneLearningInt64(source.CourseEnrollmentID),
		Mode:               source.Mode, CurrentQuestionID: cloneLearningInt64(source.CurrentQuestionID),
		Status: source.Status, StartedAt: cloneLearningTime(source.StartedAt),
		CompletedAt:    cloneLearningTime(source.CompletedAt),
		LastActivityAt: cloneLearningTime(source.LastActivityAt),
		CreatedAt:      source.CreatedAt, UpdatedAt: source.UpdatedAt,
	}
}

func mapLessonProgress(source domain.Progress) LessonProgress {
	return LessonProgress{
		Enrollment:        mapLessonEnrollment(source.Enrollment),
		AnsweredQuestions: source.AnsweredQuestions, TotalQuestions: source.TotalQuestions,
		RemainingQuestions: source.RemainingQuestions, IsComplete: source.IsComplete,
		FirstQuestionID:    cloneLearningInt64(source.FirstQuestionID),
		PreviousQuestionID: cloneLearningInt64(source.PreviousQuestionID),
		NextQuestionID:     cloneLearningInt64(source.NextQuestionID),
	}
}

func mapSavedAnswer(source domain.SavedAnswer) SavedAnswer {
	return SavedAnswer{
		AnswerID: source.AnswerID, AttemptID: source.AttemptID, AnswerText: source.AnswerText,
		SelectedOptionIDs: append([]int64(nil), source.SelectedOptionIDs...),
		ProcessingStatus:  source.ProcessingStatus, Replayed: source.Replayed,
		UpdatedAt: source.UpdatedAt,
	}
}

func mapAnswerAttempt(source *domain.AnswerAttempt) *AnswerAttempt {
	if source == nil {
		return nil
	}
	return &AnswerAttempt{
		ID: source.ID, AnswerID: source.AnswerID, SubmittedAnswer: source.SubmittedAnswer,
		ProcessingStatus:  source.ProcessingStatus,
		EvaluationResult:  cloneLearningString(source.EvaluationResult),
		Explanation:       cloneLearningString(source.Explanation),
		MissingPoints:     append([]string(nil), source.MissingPoints...),
		ReviewDecision:    cloneLearningString(source.ReviewDecision),
		ReviewFeedback:    cloneLearningString(source.ReviewFeedback),
		ReviewedAt:        cloneLearningTime(source.ReviewedAt),
		SelectedOptionIDs: append([]int64(nil), source.SelectedOptionIDs...),
		CreatedAt:         source.CreatedAt, CompletedAt: cloneLearningTime(source.CompletedAt),
	}
}

func mapNavigationState(source domain.NavigationState) NavigationState {
	options := make([]LessonQuestionOption, 0, len(source.Question.Options))
	for _, option := range source.Question.Options {
		options = append(options, LessonQuestionOption{ID: option.ID, Key: option.Key, Text: option.Text})
	}
	passages := make([]LessonBiblePassage, 0, len(source.Question.BiblePassages))
	for _, passage := range source.Question.BiblePassages {
		passages = append(passages, LessonBiblePassage{
			ID: passage.ID, BookName: passage.BookName, Chapter: passage.Chapter,
			StartVerse: passage.StartVerse, EndVerse: passage.EndVerse,
			TranslationName: cloneLearningString(passage.TranslationName),
			PassageText:     cloneLearningString(passage.PassageText),
			SourceNote:      cloneLearningString(passage.SourceNote),
		})
	}
	var saved *SavedAnswer
	if source.SavedAnswer != nil {
		value := mapSavedAnswer(*source.SavedAnswer)
		saved = &value
	}
	return NavigationState{
		Question: LessonQuestion{
			ID: source.Question.ID, LessonVersionID: source.Question.LessonVersionID,
			QuestionNumber: source.Question.QuestionNumber, Prompt: source.Question.Prompt,
			AnswerType: source.Question.AnswerType, Note: cloneLearningString(source.Question.Note), Options: options,
			BiblePassages: passages, CreatedAt: source.Question.CreatedAt, UpdatedAt: source.Question.UpdatedAt,
		},
		SavedAnswer: saved, LatestAttempt: mapAnswerAttempt(source.LatestAttempt),
		Progress: mapLessonProgress(source.Progress), StaleCallback: source.StaleCallback,
	}
}

func cloneLearningInt64(value *int64) *int64 {
	if value == nil {
		return nil
	}
	copyValue := *value
	return &copyValue
}

func cloneLearningInt32(value *int32) *int32 {
	if value == nil {
		return nil
	}
	copyValue := *value
	return &copyValue
}

func cloneLearningTime(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	copyValue := *value
	return &copyValue
}

func cloneLearningString(value *string) *string {
	if value == nil {
		return nil
	}
	copyValue := *value
	return &copyValue
}

var _ StudentLearning = (*studentLearningFacade)(nil)
