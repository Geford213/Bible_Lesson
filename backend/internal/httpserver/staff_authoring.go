package httpserver

import (
	"context"
	"errors"
	"mime"
	"net/http"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

func (h handlers) staffListCourseCategories(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	identity, ok := r.Context().Value(staffSessionContextKey{}).(domain.StaffSessionIdentity)
	if !ok || identity.StaffID <= 0 {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	if !staffHasRole(identity, "administrator") {
		writeJSON(w, http.StatusForbidden, apiErrorResponse{Error: "insufficient_permissions"})
		return
	}
	categoryAPI, ok := h.authoring.(interface {
		ListCourseCategoriesForStaff(context.Context) ([]domain.CourseCategory, error)
	})
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "course_categories_unavailable"})
		return
	}
	categories, err := categoryAPI.ListCourseCategoriesForStaff(r.Context())
	if err != nil {
		h.writeAPIError(w, err, "получить категории курсов")
		return
	}
	if categories == nil {
		categories = make([]domain.CourseCategory, 0)
	}
	writeJSON(w, http.StatusOK, staffCourseCategoriesResponse{Categories: categories})
}

func (h handlers) staffCreateCourseCategory(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	identity, ok := r.Context().Value(staffSessionContextKey{}).(domain.StaffSessionIdentity)
	if !ok || identity.StaffID <= 0 {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	if !staffHasRole(identity, "administrator") {
		writeJSON(w, http.StatusForbidden, apiErrorResponse{Error: "insufficient_permissions"})
		return
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeJSON(w, http.StatusUnsupportedMediaType, apiErrorResponse{Error: "content_type_must_be_json"})
		return
	}
	var input staffCreateCourseCategoryRequest
	if err := decodeJSONBodyWithLimit(w, r, &input, maxStaffAdminBodyBytes); err != nil {
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_request"})
		return
	}
	categoryAPI, ok := h.authoring.(interface {
		CreateCourseCategory(context.Context, string, int64) (domain.CourseCategory, error)
	})
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "course_categories_unavailable"})
		return
	}
	category, err := categoryAPI.CreateCourseCategory(r.Context(), input.Title, identity.StaffID)
	if err != nil {
		h.writeAPIError(w, err, "создать категорию курсов")
		return
	}
	writeJSON(w, http.StatusCreated, category)
}

func (h handlers) staffListCourses(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	identity, ok := r.Context().Value(staffSessionContextKey{}).(domain.StaffSessionIdentity)
	if !ok || identity.StaffID <= 0 {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	// This projection includes draft and archived courses; it is not the public
	// catalog and must remain administrator-only.
	if !staffHasRole(identity, "administrator") {
		writeJSON(w, http.StatusForbidden, apiErrorResponse{Error: "insufficient_permissions"})
		return
	}
	courses, err := h.authoring.ListCoursesForStaff(r.Context())
	if err != nil {
		h.writeAPIError(w, err, "получить список курсов для сотрудника")
		return
	}
	if courses == nil {
		courses = make([]domain.Course, 0)
	}
	writeJSON(w, http.StatusOK, staffCoursesResponse{Courses: courses})
}

// staffBrowseCourses exposes the read-only course overview to curators and administrators.
// Unlike the student catalog, it includes existing draft and archived courses so staff
// can inspect the complete course library without receiving authoring permissions.
func (h handlers) staffBrowseCourses(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	identity, ok := r.Context().Value(staffSessionContextKey{}).(domain.StaffSessionIdentity)
	if !ok || identity.StaffID <= 0 {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	if !staffHasRole(identity, "curator") && !staffHasRole(identity, "administrator") {
		writeJSON(w, http.StatusForbidden, apiErrorResponse{Error: "insufficient_permissions"})
		return
	}
	courses, err := h.authoring.ListCoursesForStaff(r.Context())
	if err != nil {
		h.writeAPIError(w, err, "получить список курсов для просмотра")
		return
	}
	if courses == nil {
		courses = make([]domain.Course, 0)
	}
	writeJSON(w, http.StatusOK, staffCoursesResponse{Courses: courses})
}

// staffBrowseCourseLessons exposes lesson titles and status only. Question prompts,
// expected answers, and authoring operations remain administrator-only.
func (h handlers) staffBrowseCourseLessons(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	identity, ok := r.Context().Value(staffSessionContextKey{}).(domain.StaffSessionIdentity)
	if !ok || identity.StaffID <= 0 {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	if !staffHasRole(identity, "curator") && !staffHasRole(identity, "administrator") {
		writeJSON(w, http.StatusForbidden, apiErrorResponse{Error: "insufficient_permissions"})
		return
	}
	courseID, ok := parsePositiveID(w, r.PathValue("courseID"))
	if !ok {
		return
	}
	lessons, err := h.authoring.ListLessonsForStaffByCourseID(r.Context(), courseID)
	if err != nil {
		h.writeAPIError(w, err, "получить уроки курса для просмотра")
		return
	}
	if lessons == nil {
		lessons = make([]domain.StaffLesson, 0)
	}
	writeJSON(w, http.StatusOK, staffLessonsResponse{Lessons: lessons})
}

func (h handlers) staffListLessonsForCourse(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	identity, ok := r.Context().Value(staffSessionContextKey{}).(domain.StaffSessionIdentity)
	if !ok || identity.StaffID <= 0 {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	// The staff authoring listing exposes the latest version, including drafts.
	// Curators must use the assignment-scoped learning APIs instead.
	if !staffHasRole(identity, "administrator") {
		writeJSON(w, http.StatusForbidden, apiErrorResponse{Error: "insufficient_permissions"})
		return
	}
	courseID, ok := parsePositiveID(w, r.PathValue("courseID"))
	if !ok {
		return
	}
	lessons, err := h.authoring.ListLessonsForStaffByCourseID(r.Context(), courseID)
	if err != nil {
		h.writeAPIError(w, err, "получить список уроков для сотрудника")
		return
	}
	if lessons == nil {
		lessons = make([]domain.StaffLesson, 0)
	}
	writeJSON(w, http.StatusOK, staffLessonsResponse{Lessons: lessons})
}

func (h handlers) staffListQuestionsForVersion(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	identity, ok := r.Context().Value(staffSessionContextKey{}).(domain.StaffSessionIdentity)
	if !ok || identity.StaffID <= 0 {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	// This response includes expected answers, grading criteria and correct
	// options. Curators must use the assignment-scoped review API instead.
	if !staffHasRole(identity, "administrator") {
		writeJSON(w, http.StatusForbidden, apiErrorResponse{Error: "insufficient_permissions"})
		return
	}
	versionID, ok := parsePositiveID(w, r.PathValue("versionID"))
	if !ok {
		return
	}
	questions, err := h.authoring.ListQuestionsForStaffVersion(r.Context(), versionID)
	if err != nil {
		h.writeAPIError(w, err, "получить вопросы версии для сотрудника")
		return
	}
	response := staffQuestionsResponse{Questions: make([]staffQuestionResponse, 0, len(questions))}
	for _, question := range questions {
		item := staffQuestionResponse{
			ID: question.ID, LessonVersionID: question.LessonVersionID,
			QuestionNumber: question.QuestionNumber, Prompt: question.Prompt,
			ExpectedAnswer: question.ExpectedAnswer, AnswerType: question.AnswerType,
			ExpectedExplanation: question.ExpectedExplanation, Note: question.Note,
			Criteria: question.Criteria, Options: make([]staffQuestionOptionResponse, 0, len(question.Options)),
			CommonMistakes: question.CommonMistakes, BiblePassages: question.BiblePassages,
			CreatedAt: question.CreatedAt, UpdatedAt: question.UpdatedAt,
		}
		if item.Criteria == nil {
			item.Criteria = make([]domain.QuestionCriterion, 0)
		}
		if item.CommonMistakes == nil {
			item.CommonMistakes = make([]domain.CommonMistake, 0)
		}
		if item.BiblePassages == nil {
			item.BiblePassages = make([]domain.BiblePassage, 0)
		}
		for _, option := range question.Options {
			item.Options = append(item.Options, staffQuestionOptionResponse{
				ID: option.ID, Key: option.Key, Text: option.Text, IsCorrect: option.IsCorrect,
			})
		}
		response.Questions = append(response.Questions, item)
	}
	writeJSON(w, http.StatusOK, response)
}

func (h handlers) staffCreateDraftCourse(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	identity, ok := r.Context().Value(staffSessionContextKey{}).(domain.StaffSessionIdentity)
	if !ok || identity.StaffID <= 0 {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeJSON(w, http.StatusUnsupportedMediaType, apiErrorResponse{Error: "content_type_must_be_json"})
		return
	}
	var input staffCreateDraftCourseRequest
	if err := decodeJSONBodyWithLimit(w, r, &input, maxStaffAdminBodyBytes); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeJSON(w, http.StatusRequestEntityTooLarge, apiErrorResponse{Error: "request_too_large"})
		} else {
			writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_request"})
		}
		return
	}

	course, err := h.authoring.CreateDraftCourse(r.Context(), domain.CreateCourseParams{
		CategoryID: input.CategoryID, Slug: input.Slug, Title: input.Title, Description: input.Description,
		CreatedByStaffID: identity.StaffID,
	})
	if err != nil {
		h.writeAPIError(w, err, "создать черновик курса")
		return
	}
	writeJSON(w, http.StatusCreated, course)
}

func (h handlers) staffCreateDraftLesson(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	identity, ok := r.Context().Value(staffSessionContextKey{}).(domain.StaffSessionIdentity)
	if !ok || identity.StaffID <= 0 {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	courseID, ok := parsePositiveID(w, r.PathValue("courseID"))
	if !ok {
		return
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeJSON(w, http.StatusUnsupportedMediaType, apiErrorResponse{Error: "content_type_must_be_json"})
		return
	}
	var input staffCreateDraftLessonRequest
	if err := decodeJSONBodyWithLimit(w, r, &input, maxStaffAdminBodyBytes); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeJSON(w, http.StatusRequestEntityTooLarge, apiErrorResponse{Error: "request_too_large"})
		} else {
			writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_request"})
		}
		return
	}

	lesson, err := h.authoring.CreateDraftLesson(r.Context(), domain.CreateLessonParams{
		CourseID: courseID, Title: input.Title, Description: input.Description,
		CreatedByStaffID: identity.StaffID,
	})
	if err != nil {
		h.writeAPIError(w, err, "создать черновик урока")
		return
	}
	writeJSON(w, http.StatusCreated, toLessonResponse(lesson))
}

func (h handlers) staffUpdateDraftLessonVersion(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	identity, ok := r.Context().Value(staffSessionContextKey{}).(domain.StaffSessionIdentity)
	if !ok || identity.StaffID <= 0 {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	versionID, ok := parsePositiveID(w, r.PathValue("versionID"))
	if !ok {
		return
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeJSON(w, http.StatusUnsupportedMediaType, apiErrorResponse{Error: "content_type_must_be_json"})
		return
	}
	var input staffUpdateDraftLessonVersionRequest
	if err := decodeJSONBodyWithLimit(w, r, &input, maxStaffAdminBodyBytes); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeJSON(w, http.StatusRequestEntityTooLarge, apiErrorResponse{Error: "request_too_large"})
		} else {
			writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_request"})
		}
		return
	}
	if err := h.authoring.UpdateDraftLessonVersion(
		r.Context(), versionID, input.Title, input.Description, identity.StaffID,
	); err != nil {
		h.writeAPIError(w, err, "обновить черновую версию урока")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h handlers) staffCreateDraftRevision(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	identity, ok := r.Context().Value(staffSessionContextKey{}).(domain.StaffSessionIdentity)
	if !ok || identity.StaffID <= 0 {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	lessonID, ok := parsePositiveID(w, r.PathValue("lessonID"))
	if !ok {
		return
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeJSON(w, http.StatusUnsupportedMediaType, apiErrorResponse{Error: "content_type_must_be_json"})
		return
	}
	var input staffCreateDraftRevisionRequest
	if err := decodeJSONBodyWithLimit(w, r, &input, maxStaffAdminBodyBytes); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeJSON(w, http.StatusRequestEntityTooLarge, apiErrorResponse{Error: "request_too_large"})
		} else {
			writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_request"})
		}
		return
	}

	lesson, err := h.authoring.CreateDraftRevision(r.Context(), lessonID, identity.StaffID)
	if err != nil {
		h.writeAPIError(w, err, "создать черновую версию урока")
		return
	}
	writeJSON(w, http.StatusCreated, staffDraftRevisionResponse{
		ID: lesson.ID, CourseID: lesson.CourseID, CourseTitle: lesson.CourseTitle,
		Position: lesson.Position, LessonVersionID: lesson.LessonVersionID,
		VersionNumber: lesson.VersionNumber, VersionStatus: "draft", Title: lesson.Title,
		Description: lesson.Description, QuestionCount: lesson.QuestionCount,
	})
}

func (h handlers) staffCreateQuestion(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	identity, ok := r.Context().Value(staffSessionContextKey{}).(domain.StaffSessionIdentity)
	if !ok || identity.StaffID <= 0 {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	versionID, ok := parsePositiveID(w, r.PathValue("versionID"))
	if !ok {
		return
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeJSON(w, http.StatusUnsupportedMediaType, apiErrorResponse{Error: "content_type_must_be_json"})
		return
	}
	var input staffCreateQuestionRequest
	if err := decodeJSONBodyWithLimit(w, r, &input, maxStaffAdminBodyBytes); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeJSON(w, http.StatusRequestEntityTooLarge, apiErrorResponse{Error: "request_too_large"})
		} else {
			writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_request"})
		}
		return
	}

	question, err := h.authoring.CreateQuestion(r.Context(), domain.CreateQuestionParams{
		LessonVersionID: versionID,
		QuestionNumber:  input.QuestionNumber, Prompt: input.Prompt, ExpectedAnswer: input.ExpectedAnswer,
		AnswerType: input.AnswerType, ExpectedExplanation: input.ExpectedExplanation, Note: input.Note,
		Criteria: input.Criteria, Options: input.Options, CommonMistakes: input.CommonMistakes,
		BiblePassages: input.BiblePassages, CreatedByStaffID: identity.StaffID,
	})
	if err != nil {
		h.writeAPIError(w, err, "создать вопрос черновой версии урока")
		return
	}
	writeJSON(w, http.StatusCreated, staffCreatedQuestionResponse{
		ID: question.ID, LessonVersionID: question.LessonVersionID,
		QuestionNumber: question.QuestionNumber, AnswerType: question.AnswerType,
		CreatedAt: question.CreatedAt, UpdatedAt: question.UpdatedAt,
	})
}

func (h handlers) staffUpdateQuestion(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	identity, ok := r.Context().Value(staffSessionContextKey{}).(domain.StaffSessionIdentity)
	if !ok || identity.StaffID <= 0 {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	versionID, ok := parsePositiveID(w, r.PathValue("versionID"))
	if !ok {
		return
	}
	questionID, ok := parsePositiveID(w, r.PathValue("questionID"))
	if !ok {
		return
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeJSON(w, http.StatusUnsupportedMediaType, apiErrorResponse{Error: "content_type_must_be_json"})
		return
	}
	var input staffCreateQuestionRequest
	if err := decodeJSONBodyWithLimit(w, r, &input, maxStaffAdminBodyBytes); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeJSON(w, http.StatusRequestEntityTooLarge, apiErrorResponse{Error: "request_too_large"})
		} else {
			writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_request"})
		}
		return
	}

	question, err := h.authoring.UpdateQuestion(r.Context(), questionID, domain.CreateQuestionParams{
		LessonVersionID: versionID,
		QuestionNumber:  input.QuestionNumber, Prompt: input.Prompt, ExpectedAnswer: input.ExpectedAnswer,
		AnswerType: input.AnswerType, ExpectedExplanation: input.ExpectedExplanation, Note: input.Note,
		Criteria: input.Criteria, Options: input.Options, CommonMistakes: input.CommonMistakes,
		BiblePassages: input.BiblePassages,
	}, identity.StaffID)
	if err != nil {
		h.writeAPIError(w, err, "обновить вопрос черновой версии урока")
		return
	}
	writeJSON(w, http.StatusOK, staffUpdatedQuestionResponse{
		ID: question.ID, LessonVersionID: question.LessonVersionID,
		QuestionNumber: question.QuestionNumber, AnswerType: question.AnswerType,
		UpdatedAt: question.UpdatedAt,
	})
}

func (h handlers) staffPublishCourse(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	identity, ok := r.Context().Value(staffSessionContextKey{}).(domain.StaffSessionIdentity)
	if !ok || identity.StaffID <= 0 {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	courseID, ok := parsePositiveID(w, r.PathValue("courseID"))
	if !ok {
		return
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeJSON(w, http.StatusUnsupportedMediaType, apiErrorResponse{Error: "content_type_must_be_json"})
		return
	}
	var input staffPublishCourseRequest
	if err := decodeJSONBodyWithLimit(w, r, &input, maxStaffAdminBodyBytes); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeJSON(w, http.StatusRequestEntityTooLarge, apiErrorResponse{Error: "request_too_large"})
		} else {
			writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_request"})
		}
		return
	}

	if err := h.authoring.PublishCourse(r.Context(), courseID, identity.StaffID); err != nil {
		h.writeAPIError(w, err, "опубликовать курс")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h handlers) staffPublishLessonVersion(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	identity, ok := r.Context().Value(staffSessionContextKey{}).(domain.StaffSessionIdentity)
	if !ok || identity.StaffID <= 0 {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	versionID, ok := parsePositiveID(w, r.PathValue("versionID"))
	if !ok {
		return
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeJSON(w, http.StatusUnsupportedMediaType, apiErrorResponse{Error: "content_type_must_be_json"})
		return
	}
	var input staffPublishLessonVersionRequest
	if err := decodeJSONBodyWithLimit(w, r, &input, maxStaffAdminBodyBytes); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeJSON(w, http.StatusRequestEntityTooLarge, apiErrorResponse{Error: "request_too_large"})
		} else {
			writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_request"})
		}
		return
	}

	if err := h.authoring.PublishLessonVersion(r.Context(), versionID, identity.StaffID); err != nil {
		h.writeAPIError(w, err, "опубликовать версию урока")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
