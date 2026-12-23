package service

import (
	"context"
	"fmt"
	"strings"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

type SubmissionResult struct {
	Answer   domain.SavedAnswer
	Progress domain.Progress
}

// SubmitAnswer сохраняет ответ и непроверенную попытку. Здесь намеренно нет эвристической оценки.
func (s *LearningService) SubmitAnswer(ctx context.Context, params domain.AnswerSubmission) (SubmissionResult, error) {
	if params.StudentID <= 0 || params.EnrollmentID <= 0 || params.QuestionID <= 0 {
		return SubmissionResult{}, domain.ErrInvalidInput
	}
	student, err := s.students.GetByID(ctx, params.StudentID)
	if err != nil {
		return SubmissionResult{}, err
	}
	if student.AccountStatus != "active" {
		return SubmissionResult{}, domain.ErrInvalidState
	}
	enrollment, err := s.enrollments.GetByIDForStudent(ctx, params.StudentID, params.EnrollmentID)
	if err != nil {
		return SubmissionResult{}, err
	}
	if err := s.ensureCourseRunActive(ctx, enrollment); err != nil {
		return SubmissionResult{}, err
	}
	questions, err := s.listQuestionsForVersion(ctx, enrollment.LessonID, enrollment.LessonVersionID)
	if err != nil {
		return SubmissionResult{}, err
	}
	var question *domain.LessonQuestion
	for index := range questions {
		if questions[index].ID == params.QuestionID {
			question = &questions[index]
			break
		}
	}
	if question == nil {
		return SubmissionResult{}, domain.ErrNotFound
	}
	if err := validateSubmission(*question, params); err != nil {
		return SubmissionResult{}, err
	}
	answer, err := s.answers.Submit(ctx, params)
	if err != nil {
		return SubmissionResult{}, err
	}
	progress, err := s.enrollments.GetProgress(ctx, params.StudentID, params.EnrollmentID)
	if err != nil {
		return SubmissionResult{}, err
	}
	return SubmissionResult{Answer: answer, Progress: progress}, nil
}

func validateSubmission(question domain.LessonQuestion, params domain.AnswerSubmission) error {
	switch question.AnswerType {
	case "text":
		if strings.TrimSpace(params.AnswerText) == "" || len(params.SelectedOptionIDs) != 0 {
			return fmt.Errorf("%w: для вопроса со свободным текстом требуется текстовый ответ", domain.ErrInvalidInput)
		}
	case "single_choice":
		if strings.TrimSpace(params.AnswerText) != "" || len(params.SelectedOptionIDs) != 1 {
			return fmt.Errorf("%w: выберите ровно один вариант", domain.ErrInvalidInput)
		}
	case "multiple_choice":
		if strings.TrimSpace(params.AnswerText) != "" || len(params.SelectedOptionIDs) == 0 {
			return fmt.Errorf("%w: требуется выбрать один или несколько вариантов", domain.ErrInvalidInput)
		}
	default:
		return domain.ErrInvalidState
	}
	optionIDs := make(map[int64]struct{}, len(params.SelectedOptionIDs))
	for _, id := range params.SelectedOptionIDs {
		if id <= 0 {
			return domain.ErrInvalidInput
		}
		if _, exists := optionIDs[id]; exists {
			return fmt.Errorf("%w: варианты ответа не должны повторяться", domain.ErrInvalidInput)
		}
		optionIDs[id] = struct{}{}
	}
	if len(optionIDs) > 0 {
		allowed := make(map[int64]struct{}, len(question.Options))
		for _, option := range question.Options {
			allowed[option.ID] = struct{}{}
		}
		for _, id := range params.SelectedOptionIDs {
			if _, exists := allowed[id]; !exists {
				return fmt.Errorf("%w: вариант не принадлежит вопросу", domain.ErrInvalidInput)
			}
		}
	}
	return nil
}

func (s *LearningService) CompleteLesson(ctx context.Context, studentID, enrollmentID int64) (domain.Enrollment, error) {
	if err := s.requireActiveStudent(ctx, studentID); err != nil {
		return domain.Enrollment{}, err
	}
	enrollment, err := s.enrollments.GetByIDForStudent(ctx, studentID, enrollmentID)
	if err != nil {
		return domain.Enrollment{}, err
	}
	if err := s.ensureCourseRunActive(ctx, enrollment); err != nil {
		return domain.Enrollment{}, err
	}
	return s.enrollments.Complete(ctx, studentID, enrollmentID)
}
