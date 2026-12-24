package application

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/learning/ports"
)

// StartLessonCommand opens one exact lesson entry from an existing course-run snapshot.
type StartLessonCommand struct {
	StudentID   domain.StudentID
	CourseRunID domain.CourseRunID
	LessonID    domain.LessonID
}

// StudentLearningService coordinates learner-facing persistence scenarios.
// Content is read through Content & Catalog; every mutation shares the ambient
// student transaction and repeats Identity validation under the student lock.
type StudentLearningService struct {
	uow       ports.StudentUnitOfWork
	active    ports.ActiveStudentReader
	students  ports.StudentAccessChecker
	runs      ports.CourseRunStore
	openable  *OpenCourseRunLessonService
	store     ports.StudentLearningStore
	questions ports.LearningQuestionReader
}

func NewStudentLearningService(
	uow ports.StudentUnitOfWork,
	active ports.ActiveStudentReader,
	students ports.StudentAccessChecker,
	runs ports.CourseRunStore,
	openable *OpenCourseRunLessonService,
	store ports.StudentLearningStore,
	questions ports.LearningQuestionReader,
) *StudentLearningService {
	return &StudentLearningService{
		uow: uow, active: active, students: students, runs: runs,
		openable: openable, store: store, questions: questions,
	}
}

func (s *StudentLearningService) valid() bool {
	return s != nil && s.uow != nil && s.active != nil && s.students != nil &&
		s.runs != nil && s.openable != nil && s.store != nil && s.questions != nil
}

func (s *StudentLearningService) StartLesson(
	ctx context.Context,
	command StartLessonCommand,
) (domain.Enrollment, error) {
	if !s.valid() {
		return domain.Enrollment{}, domain.ErrInvalidState
	}
	if !command.StudentID.IsValid() || !command.CourseRunID.IsValid() || !command.LessonID.IsValid() {
		return domain.Enrollment{}, domain.ErrInvalidIdentifier
	}
	if err := s.active.CheckActiveStudent(ctx, command.StudentID); err != nil {
		return domain.Enrollment{}, err
	}
	lesson, err := s.openable.GetOpenableLesson(ctx, command.StudentID, command.CourseRunID, command.LessonID)
	if err != nil {
		return domain.Enrollment{}, err
	}
	run, err := s.runs.GetForStudent(ctx, command.StudentID, command.CourseRunID)
	if err != nil {
		return domain.Enrollment{}, err
	}
	questions, err := s.questions.GetLearningQuestions(
		ctx, int64(lesson.LessonID()), int64(lesson.LessonVersionID()),
	)
	if err != nil {
		return domain.Enrollment{}, err
	}
	if len(questions) == 0 {
		return domain.Enrollment{}, domain.ErrInvalidState
	}
	sort.Slice(questions, func(i, j int) bool {
		return questions[i].QuestionNumber < questions[j].QuestionNumber
	})
	questionIDs := learningQuestionIDs(questions)

	var enrollment domain.Enrollment
	err = s.uow.WithinStudent(ctx, command.StudentID, func(txCtx context.Context) error {
		if err := s.students.EnsureActiveStudent(txCtx, command.StudentID); err != nil {
			return err
		}
		var startErr error
		enrollment, startErr = s.store.StartLessonEnrollment(txCtx, domain.StartEnrollmentParams{
			StudentID:          int64(command.StudentID),
			LessonID:           int64(lesson.LessonID()),
			LessonVersionID:    int64(lesson.LessonVersionID()),
			CourseEnrollmentID: int64(command.CourseRunID),
			Mode:               string(run.Mode),
		})
		if startErr != nil {
			return startErr
		}
		if enrollment.Status != "in_progress" {
			return domain.ErrInvalidState
		}
		if enrollment.CurrentQuestionID == nil {
			progress, positionErr := s.store.OpenQuestionPosition(
				txCtx, command.StudentID, enrollment.ID,
				int64(lesson.LessonVersionID()), questions[0].ID, questionIDs,
			)
			if positionErr != nil {
				return positionErr
			}
			enrollment.CurrentQuestionID = progress.Enrollment.CurrentQuestionID
		}
		return nil
	})
	return enrollment, err
}

func (s *StudentLearningService) GetProgress(
	ctx context.Context,
	studentID domain.StudentID,
	enrollmentID int64,
) (domain.Progress, error) {
	if !s.valid() || !studentID.IsValid() || enrollmentID <= 0 {
		return domain.Progress{}, domain.ErrInvalidIdentifier
	}
	if err := s.active.CheckActiveStudent(ctx, studentID); err != nil {
		return domain.Progress{}, err
	}
	enrollment, err := s.store.GetEnrollmentForStudent(ctx, studentID, enrollmentID)
	if err != nil {
		return domain.Progress{}, err
	}
	if err := s.ensureEnrollmentRunActive(ctx, enrollment); err != nil {
		return domain.Progress{}, err
	}
	progress, err := s.store.GetProgress(ctx, studentID, enrollmentID)
	if err != nil {
		return domain.Progress{}, err
	}
	questions, err := s.questions.GetLearningQuestions(ctx, enrollment.LessonID, enrollment.LessonVersionID)
	if err != nil {
		return domain.Progress{}, err
	}
	return enrichLearningProgress(progress, questions)
}

func (s *StudentLearningService) SubmitAnswer(
	ctx context.Context,
	command domain.AnswerSubmission,
) (domain.SubmissionResult, error) {
	if !s.valid() {
		return domain.SubmissionResult{}, domain.ErrInvalidState
	}
	if command.StudentID <= 0 || command.EnrollmentID <= 0 || command.QuestionID <= 0 {
		return domain.SubmissionResult{}, domain.ErrInvalidIdentifier
	}
	studentID := domain.StudentID(command.StudentID)
	if err := s.active.CheckActiveStudent(ctx, studentID); err != nil {
		return domain.SubmissionResult{}, err
	}
	enrollment, err := s.store.GetEnrollmentForStudent(ctx, studentID, command.EnrollmentID)
	if err != nil {
		return domain.SubmissionResult{}, err
	}
	if enrollment.Status == "cancelled" ||
		(enrollment.Status == "completed" && enrollment.Mode == "curator") {
		return domain.SubmissionResult{}, domain.ErrInvalidState
	}
	questions, err := s.questions.GetLearningQuestions(ctx, enrollment.LessonID, enrollment.LessonVersionID)
	if err != nil {
		return domain.SubmissionResult{}, err
	}
	selected, ok := findLearningQuestion(questions, command.QuestionID)
	if !ok {
		return domain.SubmissionResult{}, domain.ErrNotFound
	}
	if err := validateLearningSubmission(selected, command); err != nil {
		return domain.SubmissionResult{}, err
	}
	questionIDs := learningQuestionIDs(questions)
	allowedOptionIDs := learningOptionIDs(selected.Options)

	var result domain.SubmissionResult
	err = s.uow.WithinStudent(ctx, studentID, func(txCtx context.Context) error {
		if err := s.students.EnsureActiveStudent(txCtx, studentID); err != nil {
			return err
		}
		answer, submitErr := s.store.SubmitAnswer(txCtx, ports.SubmitAnswerCommand{
			Submission:       command,
			LessonVersionID:  enrollment.LessonVersionID,
			AnswerType:       selected.AnswerType,
			QuestionIDs:      questionIDs,
			AllowedOptionIDs: allowedOptionIDs,
		})
		if submitErr != nil {
			return submitErr
		}
		progress, progressErr := s.store.GetProgress(txCtx, studentID, command.EnrollmentID)
		if progressErr != nil {
			return progressErr
		}
		progress, progressErr = enrichLearningProgress(progress, questions)
		if progressErr != nil {
			return progressErr
		}
		result = domain.SubmissionResult{Answer: answer, Progress: progress}
		return nil
	})
	return result, err
}

func (s *StudentLearningService) ensureEnrollmentRunActive(
	ctx context.Context,
	enrollment domain.Enrollment,
) error {
	if enrollment.CourseEnrollmentID == nil {
		return nil
	}
	runID, err := domain.NewCourseRunID(*enrollment.CourseEnrollmentID)
	if err != nil {
		return err
	}
	state, err := s.runs.GetForStudent(ctx, domain.StudentID(enrollment.StudentID), runID)
	if err != nil {
		return err
	}
	if state.Status != domain.CourseRunStatusInProgress ||
		string(state.Mode) != enrollment.Mode {
		return domain.ErrInvalidState
	}
	for _, lesson := range state.Lessons {
		if int64(lesson.LessonID()) == enrollment.LessonID &&
			int64(lesson.LessonVersionID()) == enrollment.LessonVersionID {
			return nil
		}
	}
	return domain.ErrLessonNotInSnapshot
}

// GetNavigationState returns learner-safe content and persisted answer state for
// one question in an enrollment, using the exact lesson version recorded in Learning.
func (s *StudentLearningService) GetNavigationState(
	ctx context.Context,
	studentID domain.StudentID,
	enrollmentID, questionID int64,
) (domain.NavigationState, error) {
	if !s.valid() || !studentID.IsValid() || enrollmentID <= 0 || questionID <= 0 {
		return domain.NavigationState{}, domain.ErrInvalidIdentifier
	}
	if err := s.active.CheckActiveStudent(ctx, studentID); err != nil {
		return domain.NavigationState{}, err
	}
	enrollment, err := s.store.GetEnrollmentForStudent(ctx, studentID, enrollmentID)
	if err != nil {
		return domain.NavigationState{}, err
	}
	if err := s.ensureEnrollmentRunActive(ctx, enrollment); err != nil {
		return domain.NavigationState{}, err
	}
	progress, err := s.store.GetProgress(ctx, studentID, enrollmentID)
	if err != nil {
		return domain.NavigationState{}, err
	}
	questions, err := s.questions.GetLearningQuestions(ctx, enrollment.LessonID, enrollment.LessonVersionID)
	if err != nil {
		return domain.NavigationState{}, err
	}
	progress, err = enrichLearningProgress(progress, questions)
	if err != nil {
		return domain.NavigationState{}, err
	}
	selected, ok := findLearningQuestion(questions, questionID)
	if !ok {
		return domain.NavigationState{}, domain.ErrNotFound
	}
	return s.navigationState(ctx, studentID, enrollmentID, enrollment.LessonVersionID, selected, progress, false)
}

func (s *StudentLearningService) CurrentQuestion(
	ctx context.Context,
	studentID domain.StudentID,
) (domain.NavigationState, error) {
	if !s.valid() || !studentID.IsValid() {
		return domain.NavigationState{}, domain.ErrInvalidIdentifier
	}
	if err := s.active.CheckActiveStudent(ctx, studentID); err != nil {
		return domain.NavigationState{}, err
	}
	enrollment, err := s.store.GetCurrentForStudent(ctx, studentID)
	if err != nil {
		return domain.NavigationState{}, err
	}
	if enrollment.Status != "in_progress" || enrollment.CurrentQuestionID == nil {
		return domain.NavigationState{}, domain.ErrNotFound
	}
	return s.GetNavigationState(ctx, studentID, enrollment.ID, *enrollment.CurrentQuestionID)
}

func (s *StudentLearningService) FirstQuestion(
	ctx context.Context,
	studentID domain.StudentID,
	enrollmentID int64,
) (domain.NavigationState, error) {
	progress, err := s.GetProgress(ctx, studentID, enrollmentID)
	if err != nil {
		return domain.NavigationState{}, err
	}
	if progress.FirstQuestionID == nil {
		return domain.NavigationState{}, domain.ErrInvalidState
	}
	return s.OpenQuestion(ctx, studentID, enrollmentID, *progress.FirstQuestionID)
}

func (s *StudentLearningService) OpenQuestion(
	ctx context.Context,
	studentID domain.StudentID,
	enrollmentID, questionID int64,
) (domain.NavigationState, error) {
	if !s.valid() || !studentID.IsValid() || enrollmentID <= 0 || questionID <= 0 {
		return domain.NavigationState{}, domain.ErrInvalidIdentifier
	}
	if err := s.active.CheckActiveStudent(ctx, studentID); err != nil {
		return domain.NavigationState{}, err
	}
	enrollment, err := s.store.GetEnrollmentForStudent(ctx, studentID, enrollmentID)
	if err != nil {
		return domain.NavigationState{}, err
	}
	questions, err := s.questions.GetLearningQuestions(ctx, enrollment.LessonID, enrollment.LessonVersionID)
	if err != nil {
		return domain.NavigationState{}, err
	}
	selected, ok := findLearningQuestion(questions, questionID)
	if !ok {
		return domain.NavigationState{}, domain.ErrNotFound
	}
	questionIDs := learningQuestionIDs(questions)

	var progress domain.Progress
	err = s.uow.WithinStudent(ctx, studentID, func(txCtx context.Context) error {
		if err := s.students.EnsureActiveStudent(txCtx, studentID); err != nil {
			return err
		}
		var openErr error
		progress, openErr = s.store.OpenQuestionPosition(
			txCtx, studentID, enrollmentID, enrollment.LessonVersionID, questionID, questionIDs,
		)
		return openErr
	})
	if err != nil {
		return domain.NavigationState{}, err
	}
	progress, err = enrichLearningProgress(progress, questions)
	if err != nil {
		return domain.NavigationState{}, err
	}
	return s.navigationState(ctx, studentID, enrollmentID, enrollment.LessonVersionID, selected, progress, false)
}

func (s *StudentLearningService) OpenCurrentQuestion(
	ctx context.Context,
	studentID domain.StudentID,
	enrollmentID, expectedQuestionID int64,
) (domain.NavigationState, error) {
	state, err := s.NavigateQuestion(ctx, studentID, enrollmentID, expectedQuestionID, 0)
	if err != nil {
		return state, err
	}
	if state.StaleCallback {
		return state, domain.ErrConflict
	}
	return state, nil
}

func (s *StudentLearningService) NextQuestion(
	ctx context.Context,
	studentID domain.StudentID,
	enrollmentID int64,
) (domain.NavigationState, error) {
	return s.NavigateQuestion(ctx, studentID, enrollmentID, 0, 1)
}

func (s *StudentLearningService) PreviousQuestion(
	ctx context.Context,
	studentID domain.StudentID,
	enrollmentID int64,
) (domain.NavigationState, error) {
	return s.NavigateQuestion(ctx, studentID, enrollmentID, 0, -1)
}

func (s *StudentLearningService) NavigateQuestion(
	ctx context.Context,
	studentID domain.StudentID,
	enrollmentID, expectedQuestionID int64,
	step int,
) (domain.NavigationState, error) {
	if !s.valid() || !studentID.IsValid() || enrollmentID <= 0 || step < -1 || step > 1 {
		return domain.NavigationState{}, domain.ErrInvalidInput
	}
	if err := s.active.CheckActiveStudent(ctx, studentID); err != nil {
		return domain.NavigationState{}, err
	}
	enrollment, err := s.store.GetEnrollmentForStudent(ctx, studentID, enrollmentID)
	if err != nil {
		return domain.NavigationState{}, err
	}
	questions, err := s.questions.GetLearningQuestions(ctx, enrollment.LessonID, enrollment.LessonVersionID)
	if err != nil {
		return domain.NavigationState{}, err
	}
	questionIDs := learningQuestionIDs(questions)

	var progress domain.Progress
	var stale bool
	var boundaryErr error
	err = s.uow.WithinStudent(ctx, studentID, func(txCtx context.Context) error {
		if err := s.students.EnsureActiveStudent(txCtx, studentID); err != nil {
			return err
		}
		var navigateErr error
		progress, stale, navigateErr = s.store.NavigateQuestion(
			txCtx, studentID, enrollmentID, enrollment.LessonVersionID,
			expectedQuestionID, questionIDs, step,
		)
		if errors.Is(navigateErr, domain.ErrNoNextQuestion) ||
			errors.Is(navigateErr, domain.ErrNoPreviousQuestion) {
			boundaryErr = navigateErr
			return nil
		}
		return navigateErr
	})
	if err != nil {
		return domain.NavigationState{}, err
	}
	progress, err = enrichLearningProgress(progress, questions)
	if err != nil {
		return domain.NavigationState{}, err
	}
	if progress.Enrollment.CurrentQuestionID == nil {
		return domain.NavigationState{Progress: progress, StaleCallback: stale}, boundaryErr
	}
	selected, ok := findLearningQuestion(questions, *progress.Enrollment.CurrentQuestionID)
	if !ok {
		return domain.NavigationState{}, domain.ErrNotFound
	}
	state, err := s.navigationState(ctx, studentID, enrollmentID, enrollment.LessonVersionID, selected, progress, stale)
	if err != nil {
		return domain.NavigationState{}, err
	}
	return state, boundaryErr
}

func (s *StudentLearningService) ListLessonQuestions(
	ctx context.Context,
	studentID domain.StudentID,
	enrollmentID int64,
) (domain.LessonQuestionsState, error) {
	if !s.valid() || !studentID.IsValid() || enrollmentID <= 0 {
		return domain.LessonQuestionsState{}, domain.ErrInvalidIdentifier
	}
	if err := s.active.CheckActiveStudent(ctx, studentID); err != nil {
		return domain.LessonQuestionsState{}, err
	}
	enrollment, err := s.store.GetEnrollmentForStudent(ctx, studentID, enrollmentID)
	if err != nil {
		return domain.LessonQuestionsState{}, err
	}
	if err := s.ensureEnrollmentRunActive(ctx, enrollment); err != nil {
		return domain.LessonQuestionsState{}, err
	}
	progress, err := s.store.GetProgress(ctx, studentID, enrollmentID)
	if err != nil {
		return domain.LessonQuestionsState{}, err
	}
	questions, err := s.questions.GetLearningQuestions(ctx, enrollment.LessonID, enrollment.LessonVersionID)
	if err != nil {
		return domain.LessonQuestionsState{}, err
	}
	progress, err = enrichLearningProgress(progress, questions)
	if err != nil {
		return domain.LessonQuestionsState{}, err
	}
	description, err := s.questions.GetLessonVersionDescription(ctx, enrollment.LessonID, enrollment.LessonVersionID)
	if err != nil {
		return domain.LessonQuestionsState{}, err
	}
	result := domain.LessonQuestionsState{
		Progress: progress, LessonDescription: description,
		Questions: make([]domain.NavigationState, 0, len(questions)),
	}
	for _, question := range questions {
		state, stateErr := s.navigationState(
			ctx, studentID, enrollmentID, enrollment.LessonVersionID, question, progress, false,
		)
		if stateErr != nil {
			return domain.LessonQuestionsState{}, stateErr
		}
		result.Questions = append(result.Questions, state)
	}
	return result, nil
}

func (s *StudentLearningService) ListAttemptHistory(
	ctx context.Context,
	studentID domain.StudentID,
	enrollmentID, questionID int64,
) ([]domain.AnswerAttempt, error) {
	if !s.valid() || !studentID.IsValid() || enrollmentID <= 0 || questionID <= 0 {
		return nil, domain.ErrInvalidIdentifier
	}
	if err := s.active.CheckActiveStudent(ctx, studentID); err != nil {
		return nil, err
	}
	enrollment, err := s.store.GetEnrollmentForStudent(ctx, studentID, enrollmentID)
	if err != nil {
		return nil, err
	}
	if err := s.ensureEnrollmentRunActive(ctx, enrollment); err != nil {
		return nil, err
	}
	questions, err := s.questions.GetLearningQuestions(ctx, enrollment.LessonID, enrollment.LessonVersionID)
	if err != nil {
		return nil, err
	}
	if _, ok := findLearningQuestion(questions, questionID); !ok {
		return nil, domain.ErrNotFound
	}
	return s.store.ListAttemptHistory(
		ctx, studentID, enrollmentID, questionID, enrollment.LessonVersionID,
	)
}

func (s *StudentLearningService) navigationState(
	ctx context.Context,
	studentID domain.StudentID,
	enrollmentID, lessonVersionID int64,
	question domain.LearningQuestion,
	progress domain.Progress,
	stale bool,
) (domain.NavigationState, error) {
	saved, latest, err := s.store.GetNavigationAnswerState(
		ctx, studentID, enrollmentID, question.ID, lessonVersionID,
	)
	if err != nil {
		return domain.NavigationState{}, err
	}
	if saved != nil {
		saved.SelectedOptionIDs = orderedLearningOptionIDs(question.Options, saved.SelectedOptionIDs)
	}
	if latest != nil {
		latest.SelectedOptionIDs = orderedLearningOptionIDs(question.Options, latest.SelectedOptionIDs)
	}
	return domain.NavigationState{
		Question: question, SavedAnswer: saved, LatestAttempt: latest,
		Progress: progress, StaleCallback: stale,
	}, nil
}

func enrichLearningProgress(
	progress domain.Progress,
	questions []domain.LearningQuestion,
) (domain.Progress, error) {
	sort.Slice(questions, func(i, j int) bool {
		return questions[i].QuestionNumber < questions[j].QuestionNumber
	})
	progress.TotalQuestions = len(questions)
	progress.RemainingQuestions = progress.TotalQuestions - progress.AnsweredQuestions
	progress.FirstQuestionID = nil
	progress.PreviousQuestionID = nil
	progress.NextQuestionID = nil
	if len(questions) > 0 {
		first := questions[0].ID
		progress.FirstQuestionID = &first
	}
	if progress.Enrollment.CurrentQuestionID != nil {
		current := *progress.Enrollment.CurrentQuestionID
		index := -1
		for i, question := range questions {
			if question.ID == current {
				index = i
				break
			}
		}
		if index < 0 {
			return domain.Progress{}, domain.ErrInvalidState
		}
		if index > 0 {
			previous := questions[index-1].ID
			progress.PreviousQuestionID = &previous
		}
		if index+1 < len(questions) {
			next := questions[index+1].ID
			progress.NextQuestionID = &next
		}
	}
	progress.IsComplete = progress.Enrollment.Status == "completed"
	return progress, nil
}

func findLearningQuestion(questions []domain.LearningQuestion, questionID int64) (domain.LearningQuestion, bool) {
	for _, question := range questions {
		if question.ID == questionID {
			return question, true
		}
	}
	return domain.LearningQuestion{}, false
}

func learningQuestionIDs(questions []domain.LearningQuestion) []int64 {
	result := make([]int64, 0, len(questions))
	for _, question := range questions {
		result = append(result, question.ID)
	}
	return result
}

func learningOptionIDs(options []domain.LearningQuestionOption) []int64 {
	result := make([]int64, 0, len(options))
	for _, option := range options {
		result = append(result, option.ID)
	}
	return result
}

func orderedLearningOptionIDs(options []domain.LearningQuestionOption, selected []int64) []int64 {
	selectedSet := make(map[int64]struct{}, len(selected))
	for _, id := range selected {
		selectedSet[id] = struct{}{}
	}
	ordered := make([]int64, 0, len(selected))
	for _, option := range options {
		if _, ok := selectedSet[option.ID]; ok {
			ordered = append(ordered, option.ID)
		}
	}
	return ordered
}

func validateLearningSubmission(question domain.LearningQuestion, command domain.AnswerSubmission) error {
	switch question.AnswerType {
	case "text":
		if strings.TrimSpace(command.AnswerText) == "" || len(command.SelectedOptionIDs) != 0 {
			return fmt.Errorf("%w: a text question requires only a text answer", domain.ErrInvalidInput)
		}
	case "single_choice":
		if strings.TrimSpace(command.AnswerText) != "" || len(command.SelectedOptionIDs) != 1 {
			return fmt.Errorf("%w: select exactly one option", domain.ErrInvalidInput)
		}
	case "multiple_choice":
		if strings.TrimSpace(command.AnswerText) != "" || len(command.SelectedOptionIDs) == 0 {
			return fmt.Errorf("%w: select one or more options", domain.ErrInvalidInput)
		}
	default:
		return domain.ErrInvalidState
	}
	allowed := make(map[int64]struct{}, len(question.Options))
	for _, option := range question.Options {
		allowed[option.ID] = struct{}{}
	}
	seen := make(map[int64]struct{}, len(command.SelectedOptionIDs))
	for _, optionID := range command.SelectedOptionIDs {
		if optionID <= 0 {
			return domain.ErrInvalidIdentifier
		}
		if _, exists := seen[optionID]; exists {
			return domain.ErrInvalidInput
		}
		if _, exists := allowed[optionID]; !exists {
			return domain.ErrInvalidInput
		}
		seen[optionID] = struct{}{}
	}
	return nil
}
