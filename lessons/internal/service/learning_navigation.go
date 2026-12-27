package service

import (
	"context"
	"errors"
	"github.com/Quantum103/Tele_arch/lessons/internal/domain"
)

type NavigationState struct {
	Question      domain.LessonQuestion
	SavedAnswer   *domain.SavedAnswer
	LatestAttempt *domain.AnswerAttempt
	Progress      domain.Progress
	StaleCallback bool
}

type LessonQuestionsState struct {
	Progress          domain.Progress
	LessonDescription *string
	Questions         []NavigationState
}

type questionPositionStore interface {
	NavigateQuestion(context.Context, int64, int64, int64, int) (domain.Progress, bool, error)
	OpenQuestionPosition(context.Context, int64, int64, int64) (domain.Progress, error)
}

type navigationAnswerStateStore interface {
	GetNavigationAnswerState(context.Context, int64, int64, int64) (*domain.SavedAnswer, *domain.AnswerAttempt, error)
}

// CurrentQuestion восстанавливает активный вопрос ученика из PostgreSQL, не полагаясь на память процесса.
func (s *LearningService) CurrentQuestion(ctx context.Context, studentID int64) (NavigationState, error) {
	if err := s.requireActiveStudent(ctx, studentID); err != nil {
		return NavigationState{}, err
	}
	store, ok := s.enrollments.(interface {
		GetCurrentForStudent(context.Context, int64) (domain.Enrollment, error)
	})
	if !ok {
		return NavigationState{}, domain.ErrInvalidState
	}
	enrollment, err := store.GetCurrentForStudent(ctx, studentID)
	if err != nil {
		return NavigationState{}, err
	}
	if enrollment.Status != "in_progress" || enrollment.CurrentQuestionID == nil {
		return NavigationState{}, domain.ErrNotFound
	}
	return s.OpenQuestion(ctx, studentID, enrollment.ID, *enrollment.CurrentQuestionID)
}

// GetProgress восстанавливает состояние прохождения исключительно из PostgreSQL.
func (s *LearningService) GetProgress(ctx context.Context, studentID, enrollmentID int64) (domain.Progress, error) {
	if err := s.requireActiveStudent(ctx, studentID); err != nil {
		return domain.Progress{}, err
	}
	return s.enrollments.GetProgress(ctx, studentID, enrollmentID)
}

func (s *LearningService) FirstQuestion(ctx context.Context, studentID, enrollmentID int64) (NavigationState, error) {
	if err := s.requireActiveStudent(ctx, studentID); err != nil {
		return NavigationState{}, err
	}
	progress, err := s.enrollments.GetProgress(ctx, studentID, enrollmentID)
	if err != nil {
		return NavigationState{}, err
	}
	if progress.FirstQuestionID == nil {
		return NavigationState{}, domain.ErrInvalidState
	}
	return s.OpenQuestion(ctx, studentID, enrollmentID, *progress.FirstQuestionID)
}

func (s *LearningService) OpenQuestion(ctx context.Context, studentID, enrollmentID, questionID int64) (NavigationState, error) {
	if studentID <= 0 || enrollmentID <= 0 || questionID <= 0 {
		return NavigationState{}, domain.ErrInvalidInput
	}
	if err := s.requireActiveStudent(ctx, studentID); err != nil { return NavigationState{}, err }
	if store, ok := s.enrollments.(questionPositionStore); ok {
		progress, err := store.OpenQuestionPosition(ctx, studentID, enrollmentID, questionID)
		if err != nil {
			return NavigationState{}, err
		}
		return s.loadNavigationStateForProgress(ctx, studentID, enrollmentID, questionID, progress)
	}
	if err := s.requireActiveStudent(ctx, studentID); err != nil {
		return NavigationState{}, err
	}
	enrollment, err := s.enrollments.GetByIDForStudent(ctx, studentID, enrollmentID)
	if err != nil {
		return NavigationState{}, err
	}
	if err := s.ensureCourseRunActive(ctx, enrollment); err != nil {
		return NavigationState{}, err
	}
	questions, err := s.questions.ListQuestionsForVersion(ctx, enrollment.LessonVersionID)
	if err != nil {
		return NavigationState{}, err
	}
	var selected *domain.LessonQuestion
	for index := range questions {
		if questions[index].ID == questionID {
			selected = &questions[index]
			break
		}
	}
	if selected == nil {
		return NavigationState{}, domain.ErrNotFound
	}
	if err := s.enrollments.SetCurrentQuestion(ctx, studentID, enrollmentID, questionID); err != nil {
		return NavigationState{}, err
	}
	progress, err := s.enrollments.GetProgress(ctx, studentID, enrollmentID)
	if err != nil {
		return NavigationState{}, err
	}
	return s.loadNavigationState(ctx, studentID, enrollmentID, *selected, progress)
}

// OpenCurrentQuestion загружает именно текущую позицию, не меняя её. При устаревшем
// callback возвращает актуальный экран и ErrConflict, не применяя действие к новому вопросу.
func (s *LearningService) OpenCurrentQuestion(
	ctx context.Context,
	studentID, enrollmentID, expectedQuestionID int64,
) (NavigationState, error) {
	state, err := s.NavigateQuestion(ctx, studentID, enrollmentID, expectedQuestionID, 0)
	if state.StaleCallback {
		return state, domain.ErrConflict
	}
	return state, err
}

func (s *LearningService) loadNavigationStateForProgress(
	ctx context.Context,
	studentID, enrollmentID, questionID int64,
	progress domain.Progress,
) (NavigationState, error) {
	questions, err := s.questions.ListQuestionsForVersion(ctx, progress.Enrollment.LessonVersionID)
	if err != nil {
		return NavigationState{}, err
	}
	for _, question := range questions {
		if question.ID == questionID {
			return s.loadNavigationState(ctx, studentID, enrollmentID, question, progress)
		}
	}
	return NavigationState{}, domain.ErrNotFound
}

func (s *LearningService) NextQuestion(ctx context.Context, studentID, enrollmentID int64) (NavigationState, error) {
	return s.NavigateQuestion(ctx, studentID, enrollmentID, 0, 1)
}

func (s *LearningService) PreviousQuestion(ctx context.Context, studentID, enrollmentID int64) (NavigationState, error) {
	return s.NavigateQuestion(ctx, studentID, enrollmentID, 0, -1)
}

// NavigateQuestion — единый путь callback-навигации. Проверка ожидаемой позиции,
// смена вопроса и получение прогресса выполняются одной операцией хранилища.
func (s *LearningService) NavigateQuestion(
	ctx context.Context,
	studentID, enrollmentID, expectedQuestionID int64,
	step int,
) (NavigationState, error) {
	if studentID <= 0 || enrollmentID <= 0 || step < -1 || step > 1 {
		return NavigationState{}, domain.ErrInvalidInput
	}
	if err := s.requireActiveStudent(ctx, studentID); err != nil { return NavigationState{}, err }
	if store, ok := s.enrollments.(questionPositionStore); ok {
		progress, stale, navigationErr := store.NavigateQuestion(
			ctx, studentID, enrollmentID, expectedQuestionID, step,
		)
		if navigationErr != nil &&
			!errors.Is(navigationErr, domain.ErrNoNextQuestion) &&
			!errors.Is(navigationErr, domain.ErrNoPreviousQuestion) {
			return NavigationState{}, navigationErr
		}
		if progress.Enrollment.CurrentQuestionID == nil {
			if navigationErr != nil {
				return NavigationState{}, navigationErr
			}
			return NavigationState{}, domain.ErrInvalidState
		}
		state, err := s.loadNavigationStateForProgress(
			ctx, studentID, enrollmentID, *progress.Enrollment.CurrentQuestionID, progress,
		)
		if err != nil {
			return NavigationState{}, err
		}
		state.StaleCallback = stale
		return state, navigationErr
	}

	if err := s.requireActiveStudent(ctx, studentID); err != nil {
		return NavigationState{}, err
	}
	progress, err := s.enrollments.GetProgress(ctx, studentID, enrollmentID)
	if err != nil {
		return NavigationState{}, err
	}
	if err := s.ensureCourseRunActive(ctx, progress.Enrollment); err != nil {
		return NavigationState{}, err
	}
	if expectedQuestionID > 0 &&
		(progress.Enrollment.CurrentQuestionID == nil ||
			*progress.Enrollment.CurrentQuestionID != expectedQuestionID) {
		if progress.Enrollment.CurrentQuestionID == nil {
			return NavigationState{}, domain.ErrInvalidState
		}
		state, openErr := s.OpenQuestion(ctx, studentID, enrollmentID, *progress.Enrollment.CurrentQuestionID)
		state.StaleCallback = true
		return state, openErr
	}
	if step == 0 {
		if progress.Enrollment.CurrentQuestionID == nil {
			return NavigationState{}, domain.ErrInvalidState
		}
		return s.OpenQuestion(ctx, studentID, enrollmentID, *progress.Enrollment.CurrentQuestionID)
	}

	questions, err := s.questions.ListQuestionsForVersion(ctx, progress.Enrollment.LessonVersionID)
	if err != nil {
		return NavigationState{}, err
	}
	if len(questions) == 0 {
		return NavigationState{}, domain.ErrInvalidState
	}
	target := 0
	if progress.Enrollment.CurrentQuestionID == nil {
		if step < 0 {
			return NavigationState{}, domain.ErrNoPreviousQuestion
		}
	} else {
		currentIndex := -1
		for index := range questions {
			if questions[index].ID == *progress.Enrollment.CurrentQuestionID {
				currentIndex = index
				break
			}
		}
		if currentIndex < 0 {
			return NavigationState{}, domain.ErrNotFound
		}
		target = currentIndex + step
		if target < 0 {
			return NavigationState{}, domain.ErrNoPreviousQuestion
		}
		if target >= len(questions) {
			return NavigationState{}, domain.ErrNoNextQuestion
		}
	}
	return s.OpenQuestion(ctx, studentID, enrollmentID, questions[target].ID)
}

func (s *LearningService) loadNavigationState(
	ctx context.Context,
	studentID, enrollmentID int64,
	question domain.LessonQuestion,
	progress domain.Progress,
) (NavigationState, error) {
	state := NavigationState{Question: question, Progress: progress}
	if store, ok := s.answers.(navigationAnswerStateStore); ok {
		answer, latest, err := store.GetNavigationAnswerState(ctx, studentID, enrollmentID, question.ID)
		if err != nil {
			return NavigationState{}, err
		}
		state.SavedAnswer = answer
		state.LatestAttempt = latest
		return state, nil
	}
	answer, err := s.answers.GetSavedAnswer(ctx, studentID, enrollmentID, question.ID)
	if err == nil {
		state.SavedAnswer = &answer
	} else if !errors.Is(err, domain.ErrNotFound) {
		return NavigationState{}, err
	}
	history, err := s.answers.ListAttemptHistory(ctx, studentID, enrollmentID, question.ID)
	if err != nil {
		return NavigationState{}, err
	}
	if len(history) > 0 {
		state.LatestAttempt = &history[0]
	}
	return state, nil
}

// ListLessonQuestions returns all questions and their saved/review states for an owned,
// active lesson enrollment. It deliberately does not change current_question_id.
func (s *LearningService) ListLessonQuestions(
	ctx context.Context,
	studentID, enrollmentID int64,
) (LessonQuestionsState, error) {
	if studentID <= 0 || enrollmentID <= 0 {
		return LessonQuestionsState{}, domain.ErrInvalidInput
	}
	if err := s.requireActiveStudent(ctx, studentID); err != nil {
		return LessonQuestionsState{}, err
	}
	progress, err := s.enrollments.GetProgress(ctx, studentID, enrollmentID)
	if err != nil {
		return LessonQuestionsState{}, err
	}
	if err := s.ensureCourseRunActive(ctx, progress.Enrollment); err != nil {
		return LessonQuestionsState{}, err
	}
	var lessonDescription *string
	if progress.Enrollment.CourseEnrollmentID != nil {
		if s.courseEnrollments == nil {
			return LessonQuestionsState{}, domain.ErrInvalidState
		}
		lesson, lessonErr := s.courseEnrollments.GetLessonForRun(
			ctx, studentID, *progress.Enrollment.CourseEnrollmentID, progress.Enrollment.LessonID,
		)
		if lessonErr != nil {
			return LessonQuestionsState{}, lessonErr
		}
		if lesson.LessonVersionID != progress.Enrollment.LessonVersionID {
			return LessonQuestionsState{}, domain.ErrInvalidState
		}
		lessonDescription = lesson.Description
	}
	questions, err := s.questions.ListQuestionsForVersion(ctx, progress.Enrollment.LessonVersionID)
	if err != nil {
		return LessonQuestionsState{}, err
	}
	result := LessonQuestionsState{
		Progress:          progress,
		LessonDescription: lessonDescription,
		Questions:         make([]NavigationState, 0, len(questions)),
	}
	for _, question := range questions {
		state, stateErr := s.loadNavigationState(ctx, studentID, enrollmentID, question, progress)
		if stateErr != nil {
			return LessonQuestionsState{}, stateErr
		}
		result.Questions = append(result.Questions, state)
	}
	return result, nil
}
