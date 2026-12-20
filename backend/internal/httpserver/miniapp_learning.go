package httpserver

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/service"
)

func (h *miniAppHandler) bootstrap(w http.ResponseWriter, r *http.Request) {
	student, ok := h.getStudent(w, r)
	if !ok {
		return
	}
	if h.deps.Catalog == nil || h.deps.Cabinet == nil || h.deps.Learning == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "mini_app_unavailable"})
		return
	}

	courses, err := h.deps.Catalog.ListCourses(r.Context())
	if err != nil {
		writeMiniAppDomainError(w, err)
		return
	}
	if courses == nil {
		courses = make([]domain.Course, 0)
	}
	cabinet, err := h.deps.Cabinet.GetStudentCabinet(r.Context(), student.ID)
	if err != nil {
		writeMiniAppDomainError(w, err)
		return
	}
	categories := make([]domain.CourseCategory, 0)
	if categoryReader, ok := h.deps.Catalog.(interface {
		ListCourseCategories(context.Context) ([]domain.CourseCategory, error)
	}); ok {
		categories, err = categoryReader.ListCourseCategories(r.Context())
		if err != nil {
			writeMiniAppDomainError(w, err)
			return
		}
	}
	if categories == nil {
		categories = make([]domain.CourseCategory, 0)
	}
	response := miniAppBootstrapResponse{
		Student:    miniAppStudentResponse{DisplayName: student.DisplayName},
		Categories: categories,
		Courses:    courses,
		Cabinet:    miniAppCabinetFromDomain(cabinet),
	}
	active, err := h.deps.Learning.ActiveCourse(r.Context(), student.ID)
	if err == nil {
		response.ActiveCourse = &active
	} else if !errors.Is(err, domain.ErrNotFound) {
		writeMiniAppDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, response)
}

func (h *miniAppHandler) course(w http.ResponseWriter, r *http.Request) {
	student, ok := h.getStudent(w, r)
	if !ok {
		return
	}
	courseID, ok := miniAppPathID(w, r, "courseID")
	if !ok {
		return
	}
	course, err := h.deps.Catalog.GetCourse(r.Context(), courseID)
	if err != nil {
		writeMiniAppDomainError(w, err)
		return
	}
	lessons, err := h.deps.Catalog.ListCourseLessons(r.Context(), courseID)
	if err != nil {
		writeMiniAppDomainError(w, err)
		return
	}
	if lessons == nil {
		lessons = make([]domain.Lesson, 0)
	}
	response := miniAppCourseResponse{Course: course, Lessons: lessons}
	if active, activeErr := h.deps.Learning.ActiveCourse(r.Context(), student.ID); activeErr == nil {
		response.ActiveCourse = &active
	} else if !errors.Is(activeErr, domain.ErrNotFound) {
		writeMiniAppDomainError(w, activeErr)
		return
	}
	writeJSON(w, http.StatusOK, response)
}

func (h *miniAppHandler) startCourse(w http.ResponseWriter, r *http.Request) {
	student, ok := h.getStudent(w, r)
	if !ok {
		return
	}
	courseID, ok := miniAppPathID(w, r, "courseID")
	if !ok {
		return
	}
	var input miniAppStartCourseRequest
	if !decodeMiniAppJSON(w, r, &input) {
		return
	}
	if input.Mode != "curator" && input.Mode != "ai" {
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_learning_mode"})
		return
	}
	progress, err := h.deps.Learning.StartCourse(r.Context(), student.ID, courseID, input.Mode)
	if err != nil {
		writeMiniAppDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, progress)
}

func (h *miniAppHandler) courseRunLessons(w http.ResponseWriter, r *http.Request) {
	student, ok := h.getStudent(w, r)
	if !ok {
		return
	}
	runID, ok := miniAppPathID(w, r, "runID")
	if !ok {
		return
	}
	lessons, err := h.deps.Learning.CourseLessons(r.Context(), student.ID, runID)
	if err != nil {
		writeMiniAppDomainError(w, err)
		return
	}
	if lessons == nil {
		lessons = make([]domain.CourseEnrollmentLesson, 0)
	}
	writeJSON(w, http.StatusOK, map[string]any{"lessons": lessons})
}

func (h *miniAppHandler) startLesson(w http.ResponseWriter, r *http.Request) {
	student, ok := h.getStudent(w, r)
	if !ok {
		return
	}
	runID, ok := miniAppPathID(w, r, "runID")
	if !ok {
		return
	}
	lessonID, ok := miniAppPathID(w, r, "lessonID")
	if !ok {
		return
	}
	active, err := h.deps.Learning.ActiveCourse(r.Context(), student.ID)
	if err != nil {
		writeMiniAppDomainError(w, err)
		return
	}
	if active.Enrollment.ID != runID || active.Enrollment.Status != "in_progress" {
		writeMiniAppDomainError(w, domain.ErrInvalidState)
		return
	}
	progress, err := h.deps.Learning.StartLessonForCourse(
		r.Context(), student.ID, runID, active.Enrollment.CourseID, lessonID,
	)
	if err != nil {
		writeMiniAppDomainError(w, err)
		return
	}
	lessonState, err := h.deps.Learning.ListLessonQuestions(r.Context(), student.ID, progress.Enrollment.ID)
	if err != nil {
		writeMiniAppDomainError(w, err)
		return
	}
	response := miniAppLessonQuestionsResponse{
		Progress:          lessonState.Progress,
		LessonDescription: lessonState.LessonDescription,
		Questions:         make([]miniAppQuestion, 0, len(lessonState.Questions)),
		AtEnd:             len(lessonState.Questions) == 0,
	}
	for _, state := range lessonState.Questions {
		response.Questions = append(response.Questions, miniAppQuestionFromState(state))
	}
	writeJSON(w, http.StatusOK, response)
}

func (h *miniAppHandler) openQuestion(w http.ResponseWriter, r *http.Request) {
	student, ok := h.getStudent(w, r)
	if !ok {
		return
	}
	enrollmentID, ok := miniAppPathID(w, r, "enrollmentID")
	if !ok {
		return
	}
	questionID, ok := miniAppPathID(w, r, "questionID")
	if !ok {
		return
	}
	lessonState, err := h.deps.Learning.ListLessonQuestions(r.Context(), student.ID, enrollmentID)
	if err != nil {
		writeMiniAppDomainError(w, err)
		return
	}
	for _, state := range lessonState.Questions {
		if state.Question.ID == questionID {
			writeJSON(w, http.StatusOK, miniAppStateResponse(state, false))
			return
		}
	}
	writeMiniAppDomainError(w, domain.ErrNotFound)
}
func (h *miniAppHandler) submitAnswer(w http.ResponseWriter, r *http.Request) {
	student, ok := h.getStudent(w, r)
	if !ok {
		return
	}
	enrollmentID, ok := miniAppPathID(w, r, "enrollmentID")
	if !ok {
		return
	}
	questionID, ok := miniAppPathID(w, r, "questionID")
	if !ok {
		return
	}
	var input miniAppAnswerRequest
	if !decodeMiniAppJSON(w, r, &input) {
		return
	}
	if strings.TrimSpace(input.IdempotencyKey) == "" || len(input.IdempotencyKey) > 128 || len(input.AnswerText) > 10000 {
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_answer"})
		return
	}
	_, err := h.deps.Learning.SubmitAnswer(r.Context(), domain.AnswerSubmission{
		StudentID: student.ID, EnrollmentID: enrollmentID, QuestionID: questionID,
		AnswerText: input.AnswerText, SelectedOptionIDs: input.SelectedOptionIDs,
		IdempotencyKey: input.IdempotencyKey,
	})
	if err != nil {
		writeMiniAppDomainError(w, err)
		return
	}
	state, err := h.deps.Learning.OpenQuestion(r.Context(), student.ID, enrollmentID, questionID)
	if err != nil {
		writeMiniAppDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, miniAppStateResponse(state, false))
}

func (h *miniAppHandler) navigateQuestion(w http.ResponseWriter, r *http.Request) {
	student, ok := h.getStudent(w, r)
	if !ok {
		return
	}
	enrollmentID, ok := miniAppPathID(w, r, "enrollmentID")
	if !ok {
		return
	}
	var input miniAppNavigateRequest
	if !decodeMiniAppJSON(w, r, &input) {
		return
	}

	var state service.NavigationState
	var err error
	switch input.Direction {
	case "next":
		state, err = h.deps.Learning.NextQuestion(r.Context(), student.ID, enrollmentID)
	case "previous":
		state, err = h.deps.Learning.PreviousQuestion(r.Context(), student.ID, enrollmentID)
	default:
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_direction"})
		return
	}
	if errors.Is(err, domain.ErrNoNextQuestion) {
		progress, progressErr := h.deps.Learning.GetProgress(r.Context(), student.ID, enrollmentID)
		if progressErr != nil {
			writeMiniAppDomainError(w, progressErr)
			return
		}
		writeJSON(w, http.StatusOK, miniAppQuestionResponse{Progress: progress, AtEnd: true})
		return
	}
	if errors.Is(err, domain.ErrNoPreviousQuestion) {
		progress, progressErr := h.deps.Learning.GetProgress(r.Context(), student.ID, enrollmentID)
		if progressErr != nil {
			writeMiniAppDomainError(w, progressErr)
			return
		}
		if progress.Enrollment.CurrentQuestionID == nil {
			writeMiniAppDomainError(w, domain.ErrInvalidState)
			return
		}
		state, err = h.deps.Learning.OpenQuestion(r.Context(), student.ID, enrollmentID, *progress.Enrollment.CurrentQuestionID)
	}
	if err != nil {
		writeMiniAppDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, miniAppStateResponse(state, false))
}

func (h *miniAppHandler) completeLesson(w http.ResponseWriter, r *http.Request) {
	student, ok := h.getStudent(w, r)
	if !ok {
		return
	}
	enrollmentID, ok := miniAppPathID(w, r, "enrollmentID")
	if !ok {
		return
	}
	if r.Body != nil {
		_ = r.Body.Close()
	}
	enrollment, err := h.deps.Learning.CompleteLesson(r.Context(), student.ID, enrollmentID)
	if err != nil {
		writeMiniAppDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, miniAppCompleteResponse{Enrollment: enrollment})
}

func miniAppCabinetFromDomain(cabinet domain.StudentCabinet) miniAppCabinetResponse {
	response := miniAppCabinetResponse{
		RegisteredAt:               cabinet.RegisteredAt,
		CompletedCourses:           cabinet.CompletedCourses,
		CompletedLessons:           cabinet.CompletedLessons,
		UnreadConversationMessages: cabinet.UnreadConversationMessages,
		Courses:                    make([]miniAppCabinetCourseResponse, 0, len(cabinet.Courses)),
	}
	for _, course := range cabinet.Courses {
		response.Courses = append(response.Courses, miniAppCabinetCourseResponse{
			CourseID:             course.CourseID,
			Title:                course.Title,
			Mode:                 course.Mode,
			Status:               course.Status,
			TotalLessons:         course.TotalLessons,
			CompletedLessons:     course.CompletedLessons,
			PendingReviews:       course.PendingReviews,
			NeedsRevisionAnswers: course.NeedsRevisionAnswers,
		})
	}
	return response
}

func miniAppQuestionFromState(state service.NavigationState) miniAppQuestion {
	question := miniAppQuestion{
		ID: state.Question.ID, Number: state.Question.QuestionNumber,
		Prompt: state.Question.Prompt, AnswerType: state.Question.AnswerType,
		Options:       make([]miniAppOption, 0, len(state.Question.Options)),
		BiblePassages: state.Question.BiblePassages,
	}
	for _, option := range state.Question.Options {
		question.Options = append(question.Options, miniAppOption{ID: option.ID, Key: option.Key, Text: option.Text})
	}
	if question.BiblePassages == nil {
		question.BiblePassages = make([]domain.BiblePassage, 0)
	}
	if state.SavedAnswer != nil {
		question.SavedAnswer = &miniAppAnswerState{
			AnswerText:        state.SavedAnswer.AnswerText,
			SelectedOptionIDs: state.SavedAnswer.SelectedOptionIDs,
			ProcessingStatus:  state.SavedAnswer.ProcessingStatus,
			UpdatedAt:         state.SavedAnswer.UpdatedAt,
		}
	}
	if state.LatestAttempt != nil {
		question.LatestAttempt = &miniAppReviewState{
			ProcessingStatus: state.LatestAttempt.ProcessingStatus,
			ReviewDecision:   state.LatestAttempt.ReviewDecision,
			ReviewFeedback:   state.LatestAttempt.ReviewFeedback,
		}
	}
	return question
}

func miniAppStateResponse(state service.NavigationState, atEnd bool) miniAppQuestionResponse {
	question := miniAppQuestionFromState(state)
	return miniAppQuestionResponse{Question: &question, Progress: state.Progress, AtEnd: atEnd}
}
