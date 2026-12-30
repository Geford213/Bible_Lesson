package handlers

import (
 "context"
 "crypto/subtle"
 "errors"
 "fmt"
 "log/slog"
  "net/http"
 "net/url"
  "strings"
 "sync"
 "time"

 "github.com/Quantum103/Tele_arch/lessons/internal/clients"
 "github.com/Quantum103/Tele_arch/lessons/internal/domain"
 "github.com/Quantum103/Tele_arch/lessons/internal/bibletext"
 "github.com/Quantum103/Tele_arch/shared/pkg/servicehttp"
)

const maxStaffLoginBodyBytes int64 = 16 << 10
const maxStaffAdminBodyBytes int64 = 1 << 20

type CatalogAPI interface {
 ListCourses(context.Context)([]domain.Course,error)
 GetCourse(context.Context,int64)(domain.Course,error)
 ListCourseLessons(context.Context,int64)([]domain.Lesson,error)
 GetLessonDetail(context.Context,int64)(domain.LessonDetail,error)
 GetLessonDetailInCourse(context.Context,int64,int64)(domain.LessonDetail,error)
 ListCourseCategories(context.Context)([]domain.CourseCategory,error)
}
type StaffAuthoringAPI interface {
 ListCourseCategoriesForStaff(context.Context)([]domain.CourseCategory,error)
 CreateCourseCategory(context.Context,string,int64)(domain.CourseCategory,error)
 ListCoursesForStaff(context.Context)([]domain.Course,error)
 ListLessonsForStaffByCourseID(context.Context,int64)([]domain.StaffLesson,error)
 ListQuestionsForStaffVersion(context.Context,int64)([]domain.LessonQuestion,error)
 CreateDraftCourse(context.Context,domain.CreateCourseParams)(domain.Course,error)
 CreateDraftLesson(context.Context,domain.CreateLessonParams)(domain.Lesson,error)
 UpdateDraftLessonVersion(context.Context,int64,string,*string,int64)error
 CreateDraftRevision(context.Context,int64,int64)(domain.Lesson,error)
 CreateQuestion(context.Context,domain.CreateQuestionParams)(domain.LessonQuestion,error)
 ImportDraftLesson(context.Context,domain.ImportDraftLessonParams)(domain.Lesson,error)
 UpdateQuestion(context.Context,int64,domain.CreateQuestionParams,int64)(domain.LessonQuestion,error)
 PublishCourse(context.Context,int64,int64)error
 PublishLessonVersion(context.Context,int64,int64)error
}
type Dependencies struct {
 Auth *clients.AuthClient
 Users *clients.UserClient
 Catalog CatalogAPI
 Authoring StaffAuthoringAPI
 CourseLearning CuratorLearningAPI
 Dashboard staffDashboardStatisticsAPI
 Bible BibleChapterAPI
 Cabinet interface{GetStudentCabinet(context.Context,int64)(domain.StudentCabinet,error)}
 Learning MiniAppLearningAPI
 PublicOrigin string
 InternalServiceTokens map[string]string
 InternalToken string // deprecated; never used as an authentication fallback
 Logger *slog.Logger
 Database interface{Ping(context.Context)error}
 Notifications interface{CheckReady(context.Context)error}
}
type handlers struct {
 auth *clients.AuthClient
 users *clients.UserClient
 catalog CatalogAPI
 authoring StaffAuthoringAPI
 courseLearning CuratorLearningAPI
 management staffDashboardStatisticsAPI
 bible BibleChapterAPI
 mini *miniAppHandler
 origin string
 internalTokens map[string]string
 internalToken string // deprecated; never used as an authentication fallback
 logger *slog.Logger
 database interface{Ping(context.Context)error}
 notifications interface{CheckReady(context.Context)error}
 limiter *requestLimiter
}
type staffSessionContextKey struct{}
type miniAppStudentKey struct{}
type BibleChapterAPI interface { GetChapter(context.Context,int,int)(bibletext.Chapter,error) }
type staffRateLimitKey struct{}

func NewHandler(d Dependencies)(http.Handler,error) {
 if d.Auth==nil||d.Users==nil||d.Catalog==nil||d.Authoring==nil||d.CourseLearning==nil||d.Dashboard==nil||d.Bible==nil||d.Learning==nil||d.Cabinet==nil {
  return nil,errors.New("Lessons HTTP dependencies are incomplete")
 }
 origin,err:=url.Parse(strings.TrimSpace(d.PublicOrigin))
 if err!=nil||origin==nil||(origin.Scheme!="https"&&origin.Scheme!="http")||origin.Host==""||origin.User!=nil||origin.Path!="" {
  return nil,errors.New("LESSONS_PUBLIC_ORIGIN must be an absolute origin")
 }
 if err := servicehttp.ValidateInternalServiceTokens(d.InternalServiceTokens); err != nil {
  return nil, fmt.Errorf("Lessons inbound peer credentials: %w", err)
 }
 if d.Logger==nil {d.Logger=slog.Default()}
 h:=&handlers{auth:d.Auth,users:d.Users,catalog:d.Catalog,authoring:d.Authoring,courseLearning:d.CourseLearning,management:d.Dashboard,bible:d.Bible,
  origin:origin.Scheme+"://"+origin.Host,internalTokens:d.InternalServiceTokens,logger:d.Logger,database:d.Database,notifications:d.Notifications,limiter:newRequestLimiter()}
 h.mini=&miniAppHandler{deps:MiniAppDependencies{Catalog:d.Catalog,Cabinet:d.Cabinet,Learning:d.Learning}}
 mux:=http.NewServeMux()
 mux.HandleFunc("GET /health/live",func(w http.ResponseWriter,_ *http.Request){writeJSON(w,http.StatusOK,map[string]string{"status":"ok"})})
 mux.HandleFunc("GET /health/ready",h.ready)
 mux.HandleFunc("GET /api/v1/courses",h.listCourses)
 mux.HandleFunc("GET /api/v1/courses/{courseID}",h.getCourse)
 mux.HandleFunc("GET /api/v1/courses/{courseID}/lessons",h.listCourseLessons)
 mux.HandleFunc("GET /api/v1/courses/{courseID}/lessons/{lessonID}",h.getLessonInCourse)
 mux.HandleFunc("GET /api/v1/lessons/{lessonID}",h.getLesson)

 admin:=http.NewServeMux()
 admin.HandleFunc("GET /api/v1/staff/admin/dashboard",h.staffDashboardStatistics)
 admin.HandleFunc("GET /api/v1/staff/admin/dashboard/statistics",h.staffDashboardStatistics)
 admin.HandleFunc("GET /api/v1/staff/admin/course-categories",h.staffListCourseCategories)
 admin.Handle("POST /api/v1/staff/admin/course-categories",h.writeCSRF(http.HandlerFunc(h.staffCreateCourseCategory)))
 admin.HandleFunc("GET /api/v1/staff/admin/courses",h.staffListCourses)
 admin.HandleFunc("GET /api/v1/staff/admin/courses/{courseID}/lessons",h.staffListLessonsForCourse)
 admin.HandleFunc("GET /api/v1/staff/admin/lesson-versions/{versionID}/questions",h.staffListQuestionsForVersion)
 admin.Handle("POST /api/v1/staff/admin/courses",h.writeCSRF(http.HandlerFunc(h.staffCreateDraftCourse)))
 admin.Handle("POST /api/v1/staff/admin/courses/{courseID}/lessons",h.writeCSRF(http.HandlerFunc(h.staffCreateDraftLesson)))
 admin.Handle("PUT /api/v1/staff/admin/lesson-versions/{versionID}",h.writeCSRF(http.HandlerFunc(h.staffUpdateDraftLessonVersion)))
 admin.Handle("POST /api/v1/staff/admin/courses/{courseID}/publish",h.writeCSRF(http.HandlerFunc(h.staffPublishCourse)))
 admin.Handle("POST /api/v1/staff/admin/lessons/{lessonID}/revisions",h.writeCSRF(http.HandlerFunc(h.staffCreateDraftRevision)))
 admin.Handle("POST /api/v1/staff/admin/lesson-versions/{versionID}/questions",h.writeCSRF(http.HandlerFunc(h.staffCreateQuestion)))
 admin.Handle("PUT /api/v1/staff/admin/lesson-versions/{versionID}/questions/{questionID}",h.writeCSRF(http.HandlerFunc(h.staffUpdateQuestion)))
 admin.Handle("POST /api/v1/staff/admin/lesson-versions/{versionID}/publish",h.writeCSRF(http.HandlerFunc(h.staffPublishLessonVersion)))
 mux.Handle("/api/v1/staff/admin/",h.requireStaff(admin,"administrator"))

 browse:=http.NewServeMux()
 browse.HandleFunc("GET /api/v1/staff/courses",h.staffBrowseCourses)
 browse.HandleFunc("GET /api/v1/staff/courses/{courseID}/lessons",h.staffBrowseCourseLessons)
 mux.Handle("/api/v1/staff/courses",h.requireStaff(browse,"curator","administrator"))
 mux.Handle("/api/v1/staff/courses/",h.requireStaff(browse,"curator","administrator"))

 learning:=http.NewServeMux()
 learning.HandleFunc("GET /api/v1/staff/course-learning/review-queue",h.staffCuratorReviewQueue)
 learning.HandleFunc("GET /api/v1/staff/course-learning/students",h.staffCuratorStudents)
 learning.HandleFunc("GET /api/v1/staff/course-learning/students/{studentID}/courses/{courseEnrollmentID}/lessons",h.staffCuratorCourseLessons)
 learning.HandleFunc("GET /api/v1/staff/course-learning/students/{studentID}/courses/{courseEnrollmentID}/lessons/{lessonID}/answers",h.staffCuratorLessonAnswers)
 learning.Handle("POST /api/v1/staff/course-learning/students/{studentID}/courses/{courseEnrollmentID}/lessons/{lessonID}/approve",h.writeCSRF(http.HandlerFunc(h.staffCuratorApproveLesson)))
 learning.Handle("POST /api/v1/staff/course-learning/attempts/{attemptID}/review",h.writeCSRF(http.HandlerFunc(h.staffCuratorReviewAttempt)))
 mux.Handle("/api/v1/staff/course-learning/",h.requireStaff(learning,"curator","administrator"))

 mini:=http.NewServeMux()
 mini.HandleFunc("GET /api/v1/miniapp/bootstrap",h.mini.bootstrap)
 mini.HandleFunc("GET /api/v1/miniapp/courses",h.mini.courses)
 mini.HandleFunc("GET /api/v1/miniapp/courses/{courseID}",h.mini.course)
 mini.Handle("POST /api/v1/miniapp/courses/{courseID}/start",h.writeMiniAppCSRF(http.HandlerFunc(h.mini.startCourse)))
 mini.HandleFunc("GET /api/v1/miniapp/course-runs/{runID}/lessons",h.mini.courseRunLessons)
 mini.Handle("POST /api/v1/miniapp/course-runs/{runID}/lessons/{lessonID}/start",h.writeMiniAppCSRF(http.HandlerFunc(h.mini.startLesson)))
 mini.HandleFunc("GET /api/v1/miniapp/lesson-enrollments/{enrollmentID}/questions/{questionID}",h.mini.openQuestion)
 mini.Handle("POST /api/v1/miniapp/lesson-enrollments/{enrollmentID}/questions/{questionID}/answer",h.writeMiniAppCSRF(http.HandlerFunc(h.mini.submitAnswer)))
 mini.Handle("POST /api/v1/miniapp/lesson-enrollments/{enrollmentID}/questions/navigate",h.writeMiniAppCSRF(http.HandlerFunc(h.mini.navigateQuestion)))
 mini.Handle("POST /api/v1/miniapp/lesson-enrollments/{enrollmentID}/complete",h.writeMiniAppCSRF(http.HandlerFunc(h.mini.completeLesson)))
 mux.Handle("/api/v1/miniapp/",h.miniAppSession(mini))

 mux.Handle("/internal/v1/lessons-bot/",h.requireInternal(h.botRoutes()))
 mux.Handle("/internal/v1/",h.requireInternal(h.internalCompatibilityRoutes()))
 return h.rateLimit(mux),nil
}

func(h *handlers)ready(w http.ResponseWriter,r *http.Request){
	ctx,cancel:=context.WithTimeout(r.Context(),3*time.Second)
	defer cancel()
	if h.database==nil || h.auth==nil || h.users==nil || h.notifications==nil {
		writeJSON(w,http.StatusServiceUnavailable,map[string]string{"status":"not_ready"})
		return
	}
	if err:=h.database.Ping(ctx);err!=nil {
		writeJSON(w,http.StatusServiceUnavailable,map[string]string{"status":"not_ready"})
		return
	}
	if err:=h.auth.CheckReady(ctx);err!=nil {
		writeJSON(w,http.StatusServiceUnavailable,map[string]string{"status":"auth_not_ready"})
		return
	}
	if err:=h.users.CheckReady(ctx);err!=nil {
		writeJSON(w,http.StatusServiceUnavailable,map[string]string{"status":"user_not_ready"})
		return
	}
	if err:=h.notifications.CheckReady(ctx);err!=nil {
		writeJSON(w,http.StatusServiceUnavailable,map[string]string{"status":"notification_not_ready"})
		return
	}
	writeJSON(w,http.StatusOK,map[string]string{"status":"ready"})
}
func(h *handlers)requireStaff(next http.Handler,roles ...string)http.Handler{
 return http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
  setNoStoreHeaders(w)
  if r.Header.Get("Origin")!=""&&!h.validOrigin(r){writeJSON(w,http.StatusForbidden,apiErrorResponse{Error:"invalid_origin"});return}
  cookie,err:=r.Cookie("staff_session");if err!=nil||strings.TrimSpace(cookie.Value)==""{writeJSON(w,http.StatusUnauthorized,apiErrorResponse{Error:"unauthorized"});return}
  identity,err:=h.auth.ValidateStaffSession(r.Context(),cookie.Value)
  if err!=nil{writeJSON(w,http.StatusUnauthorized,apiErrorResponse{Error:"unauthorized"});return}
  if identity.MustChangePassword {writeJSON(w,http.StatusForbidden,apiErrorResponse{Error:"password_change_required"});return}
  allowed:=false
  for _,required:=range roles {if staffHasRole(domain.StaffSessionIdentity{Roles:identity.Roles},required){allowed=true;break}}
  if !allowed {writeJSON(w,http.StatusForbidden,apiErrorResponse{Error:"insufficient_permissions"});return}
  ctx:=context.WithValue(r.Context(),staffSessionContextKey{},domain.StaffSessionIdentity{StaffID:identity.StaffID,DisplayName:identity.DisplayName,Email:identity.Email,Roles:identity.Roles,ExpiresAt:identity.ExpiresAt,MustChangePassword:identity.MustChangePassword,MFAAuthenticated:identity.MFAAuthenticated})
  next.ServeHTTP(w,r.WithContext(ctx))
 })
}
func(h *handlers)writeCSRF(next http.Handler)http.Handler{
 return http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
  if r.Method=="GET"||r.Method=="HEAD"||r.Method=="OPTIONS"{next.ServeHTTP(w,r);return}
  if !h.validOrigin(r){writeJSON(w,http.StatusForbidden,apiErrorResponse{Error:"invalid_origin"});return}
  csrfCookie,err:=r.Cookie("staff_csrf");if err!=nil||csrfCookie.Value==""{writeJSON(w,http.StatusForbidden,apiErrorResponse{Error:"csrf_validation_failed"});return}
  supplied:=r.Header.Get("X-CSRF-Token")
  if len(supplied)!=len(csrfCookie.Value)||subtle.ConstantTimeCompare([]byte(supplied),[]byte(csrfCookie.Value))!=1{writeJSON(w,http.StatusForbidden,apiErrorResponse{Error:"csrf_validation_failed"});return}
  next.ServeHTTP(w,r)
 })
}
func(h *handlers)writeMiniAppCSRF(next http.Handler)http.Handler{return http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){if r.Method!="GET"&&r.Method!="HEAD" {if !h.validOrigin(r)||strings.TrimSpace(r.Header.Get(miniAppInitDataHeader))=="" {writeJSON(w,http.StatusForbidden,apiErrorResponse{Error:"csrf_validation_failed"});return}};next.ServeHTTP(w,r)})}
func(h *handlers)miniAppSession(next http.Handler)http.Handler{
 return http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
  setNoStoreHeaders(w)
  if !h.validOrigin(r){writeJSON(w,http.StatusForbidden,apiErrorResponse{Error:"invalid_origin"});return}
  session,err:=r.Cookie("miniapp_session");if err!=nil||session.Value==""{writeJSON(w,http.StatusUnauthorized,apiErrorResponse{Error:"unauthorized"});return}
  identity,err:=h.auth.ValidateMiniAppSession(r.Context(),session.Value,r.Header.Get(miniAppInitDataHeader))
  if err!=nil{writeJSON(w,http.StatusUnauthorized,apiErrorResponse{Error:"unauthorized"});return}
  student,err:=h.users.GetByTelegramID(r.Context(),identity.TelegramID)
  if err!=nil||student.ID<=0{writeJSON(w,http.StatusUnauthorized,apiErrorResponse{Error:"unauthorized"});return}
  if student.AccountStatus!="active"{writeJSON(w,http.StatusForbidden,apiErrorResponse{Error:"account_inactive"});return}
  ctx:=context.WithValue(r.Context(),miniAppStudentKey{},student)
  next.ServeHTTP(w,r.WithContext(ctx))
 })
}
func(h *handlers)requireInternal(next http.Handler)http.Handler{
 return servicehttp.RequireInternalServiceTokenRoutes(h.internalTokens, lessonsInternalRoutes(), next)
}
func(h *handlers)validOrigin(r *http.Request)bool{
 raw:=strings.TrimSpace(r.Header.Get("Origin"))
 if raw=="" {return false}
 u,err:=url.Parse(raw);if err!=nil||u.User!=nil||u.Path!=""||u.RawQuery!=""||u.Fragment!=""{return false}
 return strings.EqualFold(u.Scheme+"://"+u.Host,h.origin)
}
func(h *handlers)rateLimit(next http.Handler)http.Handler{return http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
 key:=r.RemoteAddr+"|"+r.URL.Path
 if !h.limiter.allow(key,60,time.Minute){writeJSON(w,http.StatusTooManyRequests,apiErrorResponse{Error:"rate_limited"});return}
 next.ServeHTTP(w,r)
})}
type requestLimit struct{count int;expires time.Time}
type requestLimiter struct{mu sync.Mutex;items map[string]requestLimit}
func newRequestLimiter()*requestLimiter{return &requestLimiter{items:make(map[string]requestLimit)}}
func(l *requestLimiter)allow(key string,limit int,window time.Duration)bool{
 now:=time.Now();l.mu.Lock();defer l.mu.Unlock()
 if len(l.items)>10000 {for k,v:=range l.items{if now.After(v.expires){delete(l.items,k)}}}
 v:=l.items[key];if now.After(v.expires){v=requestLimit{expires:now.Add(window)}}
 if v.count>=limit {l.items[key]=v;return false};v.count++;l.items[key]=v;return true
}
func staffIdentityFromRequest(r *http.Request)domain.StaffSessionIdentity{
 identity,_:=r.Context().Value(staffSessionContextKey{}).(domain.StaffSessionIdentity);return identity
}
func staffHasRole(identity domain.StaffSessionIdentity,role string)bool{for _,r:=range identity.Roles{if r==role{return true}};return false}
func setNoStoreHeaders(w http.ResponseWriter){w.Header().Set("Cache-Control","no-store, no-cache, must-revalidate");w.Header().Set("Pragma","no-cache")}
func writeInvalidAdminRequest(w http.ResponseWriter,err error){var max *http.MaxBytesError;if errors.As(err,&max){writeJSON(w,http.StatusRequestEntityTooLarge,apiErrorResponse{Error:"request_too_large"});return};writeJSON(w,http.StatusBadRequest,apiErrorResponse{Error:"invalid_request"})}
func isDatabaseUnavailable(err error)bool{return errors.Is(err,context.DeadlineExceeded)||errors.Is(err,context.Canceled)||strings.Contains(strings.ToLower(fmt.Sprint(err)),"connection refused")||strings.Contains(strings.ToLower(fmt.Sprint(err)),"database is unavailable")}
