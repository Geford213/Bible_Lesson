package handlers

import (
	"net/http"
	"strconv"

	"github.com/Quantum103/Tele_arch/lessons/internal/domain"
)

// internalCompatibilityRoutes exposes the service-to-service DTO contract used by
// the student bot. The routes are protected by requireInternal at the mux boundary.
// All business rules remain in CatalogAPI, LearningService and StudentCabinetService.
func (h *handlers) internalCompatibilityRoutes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /internal/v1/lessons/courses/{courseID}/authoring/import-draft", h.internalImportDraftLesson)
	mux.HandleFunc("POST /internal/v1/lessons/students/progress/summary", h.internalStudentProgressSummaries)
	mux.HandleFunc("GET /internal/v1/lessons/students/{studentID}/cabinet", h.internalStudentCabinet)
	mux.HandleFunc("POST /internal/v1/lessons/privacy/export", h.internalStudentPrivacyExport)
	mux.HandleFunc("POST /internal/v1/lessons/privacy/delete", h.internalStudentPrivacyDelete)

	mux.HandleFunc("GET /internal/v1/catalog/courses", func(w http.ResponseWriter, r *http.Request) {
		items, err := h.catalog.ListCourses(r.Context())
		if err != nil { h.writeAPIError(w, err, "list catalog courses for Lessons Bot"); return }
		if items == nil { items = []domain.Course{} }
		writeJSON(w, http.StatusOK, items)
	})
	mux.HandleFunc("GET /internal/v1/catalog/courses/{courseID}", func(w http.ResponseWriter, r *http.Request) {
		id, ok := parsePositiveID(w, r.PathValue("courseID")); if !ok { return }
		item, err := h.catalog.GetCourse(r.Context(), id)
		if err != nil { h.writeAPIError(w, err, "get catalog course for Lessons Bot"); return }
		writeJSON(w, http.StatusOK, item)
	})
	mux.HandleFunc("GET /internal/v1/catalog/course-categories", func(w http.ResponseWriter, r *http.Request) {
		items, err := h.catalog.ListCourseCategories(r.Context())
		if err != nil { h.writeAPIError(w, err, "list course categories for Lessons Bot"); return }
		if items == nil { items = []domain.CourseCategory{} }
		writeJSON(w, http.StatusOK, items)
	})
	mux.HandleFunc("GET /internal/v1/catalog/courses/{courseID}/lessons", func(w http.ResponseWriter, r *http.Request) {
		id, ok := parsePositiveID(w, r.PathValue("courseID")); if !ok { return }
		items, err := h.catalog.ListCourseLessons(r.Context(), id)
		if err != nil { h.writeAPIError(w, err, "list course lessons for Lessons Bot"); return }
		if items == nil { items = []domain.Lesson{} }
		writeJSON(w, http.StatusOK, items)
	})
	mux.HandleFunc("GET /internal/v1/catalog/lessons/{lessonID}", func(w http.ResponseWriter, r *http.Request) {
		id, ok := parsePositiveID(w, r.PathValue("lessonID")); if !ok { return }
		item, err := h.catalog.GetLessonDetail(r.Context(), id)
		if err != nil { h.writeAPIError(w, err, "get lesson for Lessons Bot"); return }
		writeJSON(w, http.StatusOK, item.Lesson)
	})
	mux.HandleFunc("GET /internal/v1/catalog/courses/{courseID}/lessons/{lessonID}", func(w http.ResponseWriter, r *http.Request) {
		courseID, ok := parsePositiveID(w, r.PathValue("courseID")); if !ok { return }
		lessonID, ok := parsePositiveID(w, r.PathValue("lessonID")); if !ok { return }
		item, err := h.catalog.GetLessonDetailInCourse(r.Context(), courseID, lessonID)
		if err != nil { h.writeAPIError(w, err, "get course lesson for Lessons Bot"); return }
		writeJSON(w, http.StatusOK, item.Lesson)
	})
	mux.HandleFunc("GET /internal/v1/catalog/lessons/{lessonID}/detail", func(w http.ResponseWriter, r *http.Request) {
		id, ok := parsePositiveID(w, r.PathValue("lessonID")); if !ok { return }
		item, err := h.catalog.GetLessonDetail(r.Context(), id)
		if err != nil { h.writeAPIError(w, err, "get lesson detail for Lessons Bot"); return }
		writeJSON(w, http.StatusOK, item)
	})
	mux.HandleFunc("GET /internal/v1/catalog/courses/{courseID}/lessons/{lessonID}/detail", func(w http.ResponseWriter, r *http.Request) {
		courseID, ok := parsePositiveID(w, r.PathValue("courseID")); if !ok { return }
		lessonID, ok := parsePositiveID(w, r.PathValue("lessonID")); if !ok { return }
		item, err := h.catalog.GetLessonDetailInCourse(r.Context(), courseID, lessonID)
		if err != nil { h.writeAPIError(w, err, "get course lesson detail for Lessons Bot"); return }
		writeJSON(w, http.StatusOK, item)
	})

	mux.HandleFunc("POST /internal/v1/students/{studentID}/learning/enrollments", h.internalBotStartLesson)
	mux.HandleFunc("GET /internal/v1/students/{studentID}/learning/enrollments/{enrollmentID}/progress", h.internalBotProgress)
	mux.HandleFunc("POST /internal/v1/students/{studentID}/learning/enrollments/{enrollmentID}/questions/{questionID}/open", h.internalBotOpenQuestion)
	mux.HandleFunc("POST /internal/v1/students/{studentID}/learning/enrollments/{enrollmentID}/navigate", h.internalBotNavigate)
	mux.HandleFunc("GET /internal/v1/students/{studentID}/learning/enrollments/{enrollmentID}/current-question", h.internalBotOpenCurrentQuestion)
	mux.HandleFunc("GET /internal/v1/students/{studentID}/learning/current-question", h.internalBotCurrentQuestion)
	mux.HandleFunc("POST /internal/v1/students/{studentID}/learning/enrollments/{enrollmentID}/answers", h.internalBotSubmitAnswer)
	mux.HandleFunc("POST /internal/v1/students/{studentID}/learning/enrollments/{enrollmentID}/complete", h.internalBotCompleteLesson)

	mux.HandleFunc("POST /internal/v1/students/{studentID}/course-enrollments", h.internalBotStartCourse)
	mux.HandleFunc("GET /internal/v1/students/{studentID}/course-enrollments/active", h.internalBotActiveCourse)
	mux.HandleFunc("GET /internal/v1/students/{studentID}/course-enrollments/{runID}/lessons", h.internalBotCourseLessons)
	mux.HandleFunc("POST /internal/v1/students/{studentID}/course-enrollments/{runID}/lessons/{lessonID}/start", h.internalBotStartCourseLesson)
	mux.HandleFunc("GET /internal/v1/students/{studentID}/learning/cabinet", h.internalBotStudentCabinet)
	return mux
}

func (h *handlers) internalBotStartLesson(w http.ResponseWriter, r *http.Request) {
	studentID, ok := parsePositiveID(w, r.PathValue("studentID")); if !ok { return }
	var input struct { LessonID int64 `json:"lesson_id"`; Mode string `json:"mode"` }
	if err := decodeJSONBodyWithLimit(w, r, &input, 16<<10); err != nil { writeInvalidAdminRequest(w, err); return }
	result, err := h.mini.deps.Learning.StartLesson(r.Context(), studentID, input.LessonID, input.Mode)
	if err != nil { writeMiniAppDomainError(w, err); return }
	writeJSON(w, http.StatusOK, result)
}

func (h *handlers) internalBotProgress(w http.ResponseWriter, r *http.Request) {
	studentID, ok := parsePositiveID(w, r.PathValue("studentID")); if !ok { return }
	enrollmentID, ok := parsePositiveID(w, r.PathValue("enrollmentID")); if !ok { return }
	result, err := h.mini.deps.Learning.GetProgress(r.Context(), studentID, enrollmentID)
	if err != nil { writeMiniAppDomainError(w, err); return }
	writeJSON(w, http.StatusOK, result)
}

func (h *handlers) internalBotOpenQuestion(w http.ResponseWriter, r *http.Request) {
	studentID, ok := parsePositiveID(w, r.PathValue("studentID")); if !ok { return }
	enrollmentID, ok := parsePositiveID(w, r.PathValue("enrollmentID")); if !ok { return }
	questionID, ok := parsePositiveID(w, r.PathValue("questionID")); if !ok { return }
	result, err := h.mini.deps.Learning.OpenQuestion(r.Context(), studentID, enrollmentID, questionID)
	if err != nil { writeMiniAppDomainError(w, err); return }
	writeJSON(w, http.StatusOK, result)
}

func (h *handlers) internalBotNavigate(w http.ResponseWriter, r *http.Request) {
	studentID, ok := parsePositiveID(w, r.PathValue("studentID")); if !ok { return }
	enrollmentID, ok := parsePositiveID(w, r.PathValue("enrollmentID")); if !ok { return }
	var input struct { Step int `json:"step"`; ExpectedQuestionID int64 `json:"expected_question_id,omitempty"` }
	if err := decodeJSONBodyWithLimit(w, r, &input, 8<<10); err != nil { writeInvalidAdminRequest(w, err); return }
	result, err := h.mini.deps.Learning.NavigateQuestion(r.Context(), studentID, enrollmentID, input.ExpectedQuestionID, input.Step)
	if err != nil {
		if result.Question.ID > 0 { writeJSON(w, http.StatusConflict, result); return }
		writeMiniAppDomainError(w, err); return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *handlers) internalBotOpenCurrentQuestion(w http.ResponseWriter, r *http.Request) {
	studentID, ok := parsePositiveID(w, r.PathValue("studentID")); if !ok { return }
	enrollmentID, ok := parsePositiveID(w, r.PathValue("enrollmentID")); if !ok { return }
	expected := int64(0)
	if raw := r.URL.Query().Get("expected_question_id"); raw != "" {
		value, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || value < 0 { writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error:"invalid_request"}); return }
		expected = value
	}
	result, err := h.mini.deps.Learning.OpenCurrentQuestion(r.Context(), studentID, enrollmentID, expected)
	if err != nil {
		if result.Question.ID > 0 { writeJSON(w, http.StatusConflict, result); return }
		writeMiniAppDomainError(w, err); return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *handlers) internalBotCurrentQuestion(w http.ResponseWriter, r *http.Request) {
	studentID, ok := parsePositiveID(w, r.PathValue("studentID")); if !ok { return }
	result, err := h.mini.deps.Learning.CurrentQuestion(r.Context(), studentID)
	if err != nil { writeMiniAppDomainError(w, err); return }
	writeJSON(w, http.StatusOK, result)
}

func (h *handlers) internalBotSubmitAnswer(w http.ResponseWriter, r *http.Request) {
	studentID, ok := parsePositiveID(w, r.PathValue("studentID")); if !ok { return }
	enrollmentID, ok := parsePositiveID(w, r.PathValue("enrollmentID")); if !ok { return }
	var input struct {
		QuestionID int64 `json:"question_id"`
		AnswerText string `json:"answer_text"`
		SelectedOptionIDs []int64 `json:"selected_option_ids"`
		IdempotencyKey string `json:"idempotency_key"`
	}
	if err := decodeJSONBodyWithLimit(w, r, &input, 16<<10); err != nil { writeInvalidAdminRequest(w, err); return }
	result, err := h.mini.deps.Learning.SubmitAnswer(r.Context(), domain.AnswerSubmission{
		StudentID:studentID, EnrollmentID:enrollmentID, QuestionID:input.QuestionID,
		AnswerText:input.AnswerText, SelectedOptionIDs:input.SelectedOptionIDs, IdempotencyKey:input.IdempotencyKey,
	})
	if err != nil { writeMiniAppDomainError(w, err); return }
	writeJSON(w, http.StatusOK, result)
}

func (h *handlers) internalBotCompleteLesson(w http.ResponseWriter, r *http.Request) {
	studentID, ok := parsePositiveID(w, r.PathValue("studentID")); if !ok { return }
	enrollmentID, ok := parsePositiveID(w, r.PathValue("enrollmentID")); if !ok { return }
	result, err := h.mini.deps.Learning.CompleteLesson(r.Context(), studentID, enrollmentID)
	if err != nil { writeMiniAppDomainError(w, err); return }
	writeJSON(w, http.StatusOK, result)
}

func (h *handlers) internalBotStartCourse(w http.ResponseWriter, r *http.Request) {
	studentID, ok := parsePositiveID(w, r.PathValue("studentID")); if !ok { return }
	var input struct { CourseID int64 `json:"course_id"`; Mode string `json:"mode"` }
	if err := decodeJSONBodyWithLimit(w, r, &input, 8<<10); err != nil { writeInvalidAdminRequest(w, err); return }
	result, err := h.mini.deps.Learning.StartCourse(r.Context(), studentID, input.CourseID, input.Mode)
	if err != nil { writeMiniAppDomainError(w, err); return }
	writeJSON(w, http.StatusOK, result)
}

func (h *handlers) internalBotActiveCourse(w http.ResponseWriter, r *http.Request) {
	studentID, ok := parsePositiveID(w, r.PathValue("studentID")); if !ok { return }
	result, err := h.mini.deps.Learning.ActiveCourse(r.Context(), studentID)
	if err != nil { writeMiniAppDomainError(w, err); return }
	writeJSON(w, http.StatusOK, result)
}

func (h *handlers) internalBotCourseLessons(w http.ResponseWriter, r *http.Request) {
	studentID, ok := parsePositiveID(w, r.PathValue("studentID")); if !ok { return }
	runID, ok := parsePositiveID(w, r.PathValue("runID")); if !ok { return }
	items, err := h.mini.deps.Learning.CourseLessons(r.Context(), studentID, runID)
	if err != nil { writeMiniAppDomainError(w, err); return }
	if items == nil { items = []domain.CourseEnrollmentLesson{} }
	writeJSON(w, http.StatusOK, items)
}

func (h *handlers) internalBotStartCourseLesson(w http.ResponseWriter, r *http.Request) {
	studentID, ok := parsePositiveID(w, r.PathValue("studentID")); if !ok { return }
	runID, ok := parsePositiveID(w, r.PathValue("runID")); if !ok { return }
	lessonID, ok := parsePositiveID(w, r.PathValue("lessonID")); if !ok { return }
	var input struct { CourseID int64 `json:"course_id"` }
	if err := decodeJSONBodyWithLimit(w, r, &input, 8<<10); err != nil { writeInvalidAdminRequest(w, err); return }
	result, err := h.mini.deps.Learning.StartLessonForCourse(r.Context(), studentID, runID, input.CourseID, lessonID)
	if err != nil { writeMiniAppDomainError(w, err); return }
	writeJSON(w, http.StatusOK, result)
}

func (h *handlers) internalBotStudentCabinet(w http.ResponseWriter, r *http.Request) {
	studentID, ok := parsePositiveID(w, r.PathValue("studentID")); if !ok { return }
	cabinet, err := h.mini.deps.Cabinet.GetStudentCabinet(r.Context(), studentID)
	if err != nil { writeMiniAppDomainError(w, err); return }
	type course struct {
		CourseID int64 `json:"course_id"`
		Title string `json:"title"`
		Mode string `json:"mode"`
		Status string `json:"status"`
		TotalLessons int `json:"total_lessons"`
		CompletedLessons int `json:"completed_lessons"`
		PendingReviews int `json:"pending_reviews"`
		NeedsRevision int `json:"needs_revision"`
	}
	out := struct {
		CompletedCourses int `json:"completed_courses"`
		CompletedLessons int `json:"completed_lessons"`
		Courses []course `json:"courses"`
	}{CompletedCourses:cabinet.CompletedCourses, CompletedLessons:cabinet.CompletedLessons, Courses:make([]course,0,len(cabinet.Courses))}
	for _, item := range cabinet.Courses {
		out.Courses = append(out.Courses, course{CourseID:item.CourseID,Title:item.Title,Mode:item.Mode,Status:item.Status,TotalLessons:item.TotalLessons,CompletedLessons:item.CompletedLessons,PendingReviews:item.PendingReviews,NeedsRevision:item.NeedsRevisionAnswers})
	}
	writeJSON(w, http.StatusOK, out)
}
