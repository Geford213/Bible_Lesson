package handlers

import (
 "context"
 "encoding/json"
 "io"
 "errors"
 "net/http"
 "time"

 "github.com/Quantum103/Tele_arch/lessons/internal/domain"
 "github.com/Quantum103/Tele_arch/lessons/internal/service"
)

const miniAppInitDataHeader = "X-Telegram-Init-Data"

type MiniAppLearningAPI interface {
 StartLesson(context.Context,int64,int64,string)(domain.Progress,error)
 NavigateQuestion(context.Context,int64,int64,int64,int)(service.NavigationState,error)
 OpenCurrentQuestion(context.Context,int64,int64,int64)(service.NavigationState,error)
 CurrentQuestion(context.Context,int64)(service.NavigationState,error)
 StartCourse(context.Context,int64,int64,string)(domain.CourseEnrollmentProgress,error)
 ActiveCourse(context.Context,int64)(domain.CourseEnrollmentProgress,error)
 CourseLessons(context.Context,int64,int64)([]domain.CourseEnrollmentLesson,error)
 StartLessonForCourse(context.Context,int64,int64,int64,int64)(domain.Progress,error)
 ListLessonQuestions(context.Context,int64,int64)(service.LessonQuestionsState,error)
 GetProgress(context.Context,int64,int64)(domain.Progress,error)
 OpenQuestion(context.Context,int64,int64,int64)(service.NavigationState,error)
 NextQuestion(context.Context,int64,int64)(service.NavigationState,error)
 PreviousQuestion(context.Context,int64,int64)(service.NavigationState,error)
 SubmitAnswer(context.Context,domain.AnswerSubmission)(service.SubmissionResult,error)
 CompleteLesson(context.Context,int64,int64)(domain.Enrollment,error)
}
type MiniAppDependencies struct {
 Catalog CatalogAPI
 Cabinet interface{GetStudentCabinet(context.Context,int64)(domain.StudentCabinet,error)}
 Learning MiniAppLearningAPI
}
type miniAppHandler struct { deps MiniAppDependencies }
func (h *miniAppHandler) getStudent(w http.ResponseWriter,r *http.Request)(domain.Student,bool) {
 student,ok:=r.Context().Value(miniAppStudentKey{}).(domain.Student)
 if !ok || student.ID<=0 { writeJSON(w,http.StatusUnauthorized,apiErrorResponse{Error:"unauthorized"});return domain.Student{},false }
 return student,true
}
type miniAppStudentResponse struct { DisplayName string `json:"display_name"` }
type miniAppCabinetCourseResponse struct {
 CourseID int64 `json:"course_id"`; Title string `json:"title"`; Mode string `json:"mode"`; Status string `json:"status"`
 TotalLessons int `json:"total_lessons"`; CompletedLessons int `json:"completed_lessons"`; PendingReviews int `json:"pending_reviews"`; NeedsRevisionAnswers int `json:"needs_revision_answers"`
}
type miniAppCabinetResponse struct {
 RegisteredAt time.Time `json:"registered_at"`; CompletedCourses int `json:"completed_courses"`; CompletedLessons int `json:"completed_lessons"`
 UnreadConversationMessages int `json:"unread_conversation_messages"`; Courses []miniAppCabinetCourseResponse `json:"courses"`
}
type miniAppBootstrapResponse struct {
 Student miniAppStudentResponse `json:"student"`; Categories []domain.CourseCategory `json:"categories"`; Courses []domain.Course `json:"courses"`
 Cabinet miniAppCabinetResponse `json:"cabinet"`; ActiveCourse *domain.CourseEnrollmentProgress `json:"active_course,omitempty"`
}
type miniAppCourseResponse struct { Course domain.Course `json:"course"`; Lessons []domain.Lesson `json:"lessons"`; ActiveCourse *domain.CourseEnrollmentProgress `json:"active_course,omitempty"` }
type miniAppAnswerState struct { AnswerText string `json:"answer_text"`; SelectedOptionIDs []int64 `json:"selected_option_ids"`; ProcessingStatus string `json:"processing_status"`; UpdatedAt time.Time `json:"updated_at"` }
type miniAppReviewState struct { ProcessingStatus string `json:"processing_status"`; ReviewDecision *string `json:"review_decision,omitempty"`; ReviewFeedback *string `json:"review_feedback,omitempty"` }
type miniAppOption struct { ID int64 `json:"id"`; Key string `json:"key"`; Text string `json:"text"` }
type miniAppQuestion struct {
 ID int64 `json:"id"`; Number int `json:"number"`; Prompt string `json:"prompt"`; AnswerType string `json:"answer_type"`
 Options []miniAppOption `json:"options"`; BiblePassages []domain.BiblePassage `json:"bible_passages"`
 SavedAnswer *miniAppAnswerState `json:"saved_answer,omitempty"`; LatestAttempt *miniAppReviewState `json:"latest_attempt,omitempty"`
}
type miniAppQuestionResponse struct { Question *miniAppQuestion `json:"question"`; Progress domain.Progress `json:"progress"`; AtEnd bool `json:"at_end"` }
type miniAppLessonQuestionsResponse struct { Questions []miniAppQuestion `json:"questions"`; Progress domain.Progress `json:"progress"`; LessonDescription *string `json:"lesson_description,omitempty"`; AtEnd bool `json:"at_end"` }
type miniAppStartCourseRequest struct { Mode string `json:"mode"` }
type miniAppAnswerRequest struct { AnswerText string `json:"answer_text"`; SelectedOptionIDs []int64 `json:"selected_option_ids"`; IdempotencyKey string `json:"idempotency_key"` }
type miniAppNavigateRequest struct { Direction string `json:"direction"` }
type miniAppCompleteResponse struct { Enrollment domain.Enrollment `json:"enrollment"` }
func miniAppCabinetFromDomain(c domain.StudentCabinet) miniAppCabinetResponse {
 r:=miniAppCabinetResponse{RegisteredAt:c.RegisteredAt,CompletedCourses:c.CompletedCourses,CompletedLessons:c.CompletedLessons,UnreadConversationMessages:c.UnreadConversationMessages,Courses:make([]miniAppCabinetCourseResponse,0,len(c.Courses))}
 for _,x:=range c.Courses {r.Courses=append(r.Courses,miniAppCabinetCourseResponse{CourseID:x.CourseID,Title:x.Title,Mode:x.Mode,Status:x.Status,TotalLessons:x.TotalLessons,CompletedLessons:x.CompletedLessons,PendingReviews:x.PendingReviews,NeedsRevisionAnswers:x.NeedsRevisionAnswers})}
 return r
}
func miniAppQuestionFromState(s service.NavigationState) miniAppQuestion {
 q:=miniAppQuestion{ID:s.Question.ID,Number:s.Question.QuestionNumber,Prompt:s.Question.Prompt,AnswerType:s.Question.AnswerType,Options:make([]miniAppOption,0,len(s.Question.Options)),BiblePassages:s.Question.BiblePassages}
 for _,o:=range s.Question.Options {q.Options=append(q.Options,miniAppOption{ID:o.ID,Key:o.Key,Text:o.Text})}
 if q.BiblePassages==nil {q.BiblePassages=[]domain.BiblePassage{}}
 if s.SavedAnswer!=nil {q.SavedAnswer=&miniAppAnswerState{AnswerText:s.SavedAnswer.AnswerText,SelectedOptionIDs:s.SavedAnswer.SelectedOptionIDs,ProcessingStatus:s.SavedAnswer.ProcessingStatus,UpdatedAt:s.SavedAnswer.UpdatedAt}}
 if s.LatestAttempt!=nil {q.LatestAttempt=&miniAppReviewState{ProcessingStatus:s.LatestAttempt.ProcessingStatus,ReviewDecision:s.LatestAttempt.ReviewDecision,ReviewFeedback:s.LatestAttempt.ReviewFeedback}}
 return q
}
func miniAppStateResponse(s service.NavigationState,end bool) miniAppQuestionResponse {q:=miniAppQuestionFromState(s);return miniAppQuestionResponse{Question:&q,Progress:s.Progress,AtEnd:end}}
func decodeMiniAppJSON(w http.ResponseWriter,r *http.Request,dst any) bool {
 r.Body=http.MaxBytesReader(w,r.Body,16<<10); dec:=json.NewDecoder(r.Body);dec.DisallowUnknownFields()
 if err:=dec.Decode(dst);err!=nil {writeJSON(w,http.StatusBadRequest,apiErrorResponse{Error:"invalid_request"});return false}
 if err:=dec.Decode(new(any));err!=io.EOF {writeJSON(w,http.StatusBadRequest,apiErrorResponse{Error:"invalid_request"});return false}
 return true
}
func miniAppPathID(w http.ResponseWriter,r *http.Request,name string)(int64,bool){return parsePositiveID(w,r.PathValue(name))}
func writeMiniAppDomainError(w http.ResponseWriter,err error) {
 switch {
 case errors.Is(err,domain.ErrNotFound):writeJSON(w,http.StatusNotFound,apiErrorResponse{Error:"not_found"})
 case errors.Is(err,domain.ErrInvalidInput):writeJSON(w,http.StatusBadRequest,apiErrorResponse{Error:"invalid_request"})
 case errors.Is(err,domain.ErrConflict):writeJSON(w,http.StatusConflict,apiErrorResponse{Error:"conflict"})
 case errors.Is(err,domain.ErrRateLimited):writeJSON(w,http.StatusTooManyRequests,apiErrorResponse{Error:"rate_limited"})
 case errors.Is(err,domain.ErrInvalidState):writeJSON(w,http.StatusConflict,apiErrorResponse{Error:"invalid_state"})
 default:writeJSON(w,http.StatusInternalServerError,apiErrorResponse{Error:"internal_error"})
 }
}

func (h *miniAppHandler) courses(w http.ResponseWriter,r *http.Request) {
 if _,ok:=h.getStudent(w,r);!ok{return}
 courses,err:=h.deps.Catalog.ListCourses(r.Context())
 if err!=nil { writeMiniAppDomainError(w,err);return }
 if courses==nil { courses=[]domain.Course{} }
 writeJSON(w,http.StatusOK,map[string]any{"courses":courses})
}


func (h *miniAppHandler) bootstrap(w http.ResponseWriter, r *http.Request) {
 student, ok := h.getStudent(w,r)
 if !ok { return }
 categories, err := h.deps.Catalog.ListCourseCategories(r.Context())
 if err != nil { writeMiniAppDomainError(w,err); return }
 courses, err := h.deps.Catalog.ListCourses(r.Context())
 if err != nil { writeMiniAppDomainError(w,err); return }
 cabinet, err := h.deps.Cabinet.GetStudentCabinet(r.Context(),student.ID)
 if err != nil { writeMiniAppDomainError(w,err); return }
 active, activeErr := h.deps.Learning.ActiveCourse(r.Context(),student.ID)
 var activeCourse *domain.CourseEnrollmentProgress
 if activeErr == nil { activeCourse = &active } else if !errors.Is(activeErr,domain.ErrNotFound) {
  writeMiniAppDomainError(w,activeErr); return
 }
 if categories == nil { categories = []domain.CourseCategory{} }
 if courses == nil { courses = []domain.Course{} }
 writeJSON(w,http.StatusOK,miniAppBootstrapResponse{
  Student:miniAppStudentResponse{DisplayName:student.DisplayName},
  Categories:categories,Courses:courses,Cabinet:miniAppCabinetFromDomain(cabinet),
  ActiveCourse:activeCourse,
 })
}

func (h *miniAppHandler) course(w http.ResponseWriter, r *http.Request) {
 student, ok := h.getStudent(w,r)
 if !ok { return }
 courseID, ok := miniAppPathID(w,r,"courseID")
 if !ok { return }
 course, err := h.deps.Catalog.GetCourse(r.Context(),courseID)
 if err != nil { writeMiniAppDomainError(w,err); return }
 lessons, err := h.deps.Catalog.ListCourseLessons(r.Context(),courseID)
 if err != nil { writeMiniAppDomainError(w,err); return }
 active, activeErr := h.deps.Learning.ActiveCourse(r.Context(),student.ID)
 var activeCourse *domain.CourseEnrollmentProgress
 if activeErr == nil && active.Enrollment.CourseID == courseID { activeCourse = &active } else if activeErr != nil && !errors.Is(activeErr,domain.ErrNotFound) {
  writeMiniAppDomainError(w,activeErr); return
 }
 if lessons == nil { lessons = []domain.Lesson{} }
 writeJSON(w,http.StatusOK,miniAppCourseResponse{Course:course,Lessons:lessons,ActiveCourse:activeCourse})
}
