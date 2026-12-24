package httpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	identityapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/api"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/service"
)

const (
	miniAppInitDataHeader     = "X-Telegram-Init-Data"
	miniAppMaxInitDataAge     = 10 * time.Minute
	miniAppFutureInitDataSkew = time.Minute
	miniAppMaxBodyBytes       = 16 << 10
)

type MiniAppStudentRegistrar interface {
	EnsureByTelegramID(context.Context, identityapi.EnsureStudentCommand) (identityapi.StudentIdentity, error)
}

type MiniAppStudentReader interface {
	GetByTelegramID(context.Context, int64) (identityapi.StudentIdentity, error)
}

type MiniAppStudentAssignmentProvisioner interface {
	EnsureCuratorAssigned(context.Context, int64) error
}

type MiniAppCabinetReader interface {
	GetStudentCabinet(context.Context, int64) (domain.StudentCabinet, error)
}

type MiniAppPersonalDataAPI interface {
	ExportPersonalData(context.Context, int64) (json.RawMessage, error)
	DeletePersonalData(context.Context, int64) error
}

type MiniAppLearningAPI interface {
	StartCourse(context.Context, int64, int64, string) (domain.CourseEnrollmentProgress, error)
	ActiveCourse(context.Context, int64) (domain.CourseEnrollmentProgress, error)
	CourseLessons(context.Context, int64, int64) ([]domain.CourseEnrollmentLesson, error)
	StartLessonForCourse(context.Context, int64, int64, int64, int64) (domain.Progress, error)
	ListLessonQuestions(context.Context, int64, int64) (service.LessonQuestionsState, error)
	GetProgress(context.Context, int64, int64) (domain.Progress, error)
	OpenQuestion(context.Context, int64, int64, int64) (service.NavigationState, error)
	NextQuestion(context.Context, int64, int64) (service.NavigationState, error)
	PreviousQuestion(context.Context, int64, int64) (service.NavigationState, error)
	SubmitAnswer(context.Context, domain.AnswerSubmission) (service.SubmissionResult, error)
	CompleteLesson(context.Context, int64, int64) (domain.Enrollment, error)
}

// MiniAppDependencies reuses the same student, catalogue and learning services as the Telegram bot.
type MiniAppConversationAPI interface {
	GetForStudent(context.Context, int64) (domain.Conversation, error)
	GetOrCreateForStudent(context.Context, int64) (domain.Conversation, error)
	ListMessagesForStudent(context.Context, int64, int64, int64, int) ([]domain.ConversationMessage, error)
	CreateStudentMiniAppMessage(context.Context, domain.CreateStudentMiniAppConversationMessageParams) (domain.ConversationMessage, error)
	MarkReadForStudent(context.Context, int64, int64) (int64, error)
	UnreadCountForStudent(context.Context, int64) (int64, error)
}

type MiniAppDependencies struct {
	BotToken            string
	Students            MiniAppStudentRegistrar
	StudentAssignments MiniAppStudentAssignmentProvisioner
	PersonalData        MiniAppPersonalDataAPI
	Cabinet             MiniAppCabinetReader
	Catalog             CatalogAPI
	Learning            MiniAppLearningAPI
	Conversations       MiniAppConversationAPI
	Sessions            MiniAppSessionStore
	RateLimiter         MiniAppRequestRateLimiter
	CookieSecure        bool
}

type miniAppHandler struct {
	deps MiniAppDependencies
}

type telegramWebAppUser struct {
	ID        int64  `json:"id"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Username  string `json:"username"`
}

type miniAppStudentResponse struct {
	DisplayName string `json:"display_name"`
}

type miniAppCabinetCourseResponse struct {
	CourseID             int64  `json:"course_id"`
	Title                string `json:"title"`
	Mode                 string `json:"mode"`
	Status               string `json:"status"`
	TotalLessons         int    `json:"total_lessons"`
	CompletedLessons     int    `json:"completed_lessons"`
	PendingReviews       int    `json:"pending_reviews"`
	NeedsRevisionAnswers int    `json:"needs_revision_answers"`
}

type miniAppCabinetResponse struct {
	RegisteredAt               time.Time                      `json:"registered_at"`
	CompletedCourses           int                            `json:"completed_courses"`
	CompletedLessons           int                            `json:"completed_lessons"`
	UnreadConversationMessages int                            `json:"unread_conversation_messages"`
	Courses                    []miniAppCabinetCourseResponse `json:"courses"`
}

type miniAppBootstrapResponse struct {
	Student      miniAppStudentResponse           `json:"student"`
	Categories   []domain.CourseCategory          `json:"categories"`
	Courses      []domain.Course                  `json:"courses"`
	Cabinet      miniAppCabinetResponse           `json:"cabinet"`
	ActiveCourse *domain.CourseEnrollmentProgress `json:"active_course,omitempty"`
}

type miniAppCourseResponse struct {
	Course       domain.Course                    `json:"course"`
	Lessons      []domain.Lesson                  `json:"lessons"`
	ActiveCourse *domain.CourseEnrollmentProgress `json:"active_course,omitempty"`
}

type miniAppAnswerState struct {
	AnswerText        string    `json:"answer_text"`
	SelectedOptionIDs []int64   `json:"selected_option_ids"`
	ProcessingStatus  string    `json:"processing_status"`
	UpdatedAt         time.Time `json:"updated_at"`
}

type miniAppReviewState struct {
	ProcessingStatus string  `json:"processing_status"`
	ReviewDecision   *string `json:"review_decision,omitempty"`
	ReviewFeedback   *string `json:"review_feedback,omitempty"`
}

type miniAppOption struct {
	ID   int64  `json:"id"`
	Key  string `json:"key"`
	Text string `json:"text"`
}

type miniAppQuestion struct {
	ID            int64                 `json:"id"`
	Number        int                   `json:"number"`
	Prompt        string                `json:"prompt"`
	AnswerType    string                `json:"answer_type"`
	Options       []miniAppOption       `json:"options"`
	BiblePassages []domain.BiblePassage `json:"bible_passages"`
	SavedAnswer   *miniAppAnswerState   `json:"saved_answer,omitempty"`
	LatestAttempt *miniAppReviewState   `json:"latest_attempt,omitempty"`
}

type miniAppQuestionResponse struct {
	Question *miniAppQuestion `json:"question"`
	Progress domain.Progress  `json:"progress"`
	AtEnd    bool             `json:"at_end"`
}

type miniAppLessonQuestionsResponse struct {
	Questions         []miniAppQuestion `json:"questions"`
	Progress          domain.Progress   `json:"progress"`
	LessonDescription *string           `json:"lesson_description,omitempty"`
	AtEnd             bool              `json:"at_end"`
}

type miniAppStartCourseRequest struct {
	Mode string `json:"mode"`
}

type miniAppAnswerRequest struct {
	AnswerText        string  `json:"answer_text"`
	SelectedOptionIDs []int64 `json:"selected_option_ids"`
	IdempotencyKey    string  `json:"idempotency_key"`
}

type miniAppNavigateRequest struct {
	Direction string `json:"direction"`
}

type miniAppCompleteResponse struct {
	Enrollment domain.Enrollment `json:"enrollment"`
}

type miniAppConversationInfo struct {
	ID     int64  `json:"id"`
	Status string `json:"status"`
}

type miniAppConversationMessage struct {
	ID          int64     `json:"id"`
	SenderType  string    `json:"sender_type"`
	MessageType string    `json:"message_type"`
	BodyText    *string   `json:"body_text,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
}

type miniAppConversationResponse struct {
	Conversation miniAppConversationInfo      `json:"conversation"`
	Messages     []miniAppConversationMessage `json:"messages"`
	HasMore      bool                         `json:"has_more"`
	UnreadCount  int64                        `json:"unread_count"`
}

type miniAppConversationMessagesResponse struct {
	Messages []miniAppConversationMessage `json:"messages"`
	HasMore  bool                         `json:"has_more"`
}

type miniAppConversationUnreadResponse struct {
	UnreadCount int64 `json:"unread_count"`
}

type miniAppConversationMessageRequest struct {
	BodyText       string `json:"body_text"`
	IdempotencyKey string `json:"idempotency_key"`
}

func NewHandlerWithTelegramMiniApp(next http.Handler, deps MiniAppDependencies) http.Handler {
	mux := http.NewServeMux()
	h := &miniAppHandler{deps: deps}
	h.register(mux)
	if next == nil {
		next = http.NotFoundHandler()
	}
	mux.Handle("/", next)

	var handler http.Handler = mux
	if deps.RateLimiter != nil {
		handler = NewMiniAppRequestRateLimitMiddleware(handler, deps.BotToken, deps.RateLimiter)
	}
	if deps.Sessions != nil {
		handler = NewMiniAppSessionMiddleware(handler, deps.Sessions, deps.BotToken, deps.CookieSecure)
	}
	// Validate browser request metadata for every Mini App route, including the
	// session exchange/status/logout endpoints and disabled-session deployments.
	handler = miniAppRequestSecurityMiddleware(handler)
	return securityHeaders(handler)
}

func (h *miniAppHandler) register(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v1/miniapp/auth/session", h.createSession)
	mux.HandleFunc("GET /api/v1/miniapp/auth/session", h.checkSession)
	mux.HandleFunc("POST /api/v1/miniapp/auth/logout", h.logoutSession)
	mux.HandleFunc("POST /api/v1/miniapp/registration", h.ensureRegisteredStudent)
	mux.HandleFunc("GET /api/v1/miniapp/privacy/export", h.exportPersonalData)
	mux.HandleFunc("DELETE /api/v1/miniapp/privacy/data", h.deletePersonalData)
	mux.HandleFunc("GET /api/v1/miniapp/bootstrap", h.bootstrap)
	mux.HandleFunc("GET /api/v1/miniapp/conversation", h.studentConversation)
	mux.HandleFunc("POST /api/v1/miniapp/conversation/read", h.studentConversationRead)
	mux.HandleFunc("GET /api/v1/miniapp/conversation/unread", h.studentConversationUnread)
	mux.HandleFunc("GET /api/v1/miniapp/conversation/messages", h.studentConversationMessages)
	mux.HandleFunc("POST /api/v1/miniapp/conversation/messages", h.studentSendConversationMessage)
	mux.HandleFunc("GET /api/v1/miniapp/courses/{courseID}", h.course)
	mux.HandleFunc("POST /api/v1/miniapp/courses/{courseID}/start", h.startCourse)
	mux.HandleFunc("GET /api/v1/miniapp/course-runs/{runID}/lessons", h.courseRunLessons)
	mux.HandleFunc("POST /api/v1/miniapp/course-runs/{runID}/lessons/{lessonID}/start", h.startLesson)
	mux.HandleFunc("GET /api/v1/miniapp/lesson-enrollments/{enrollmentID}/questions/{questionID}", h.openQuestion)
	mux.HandleFunc("POST /api/v1/miniapp/lesson-enrollments/{enrollmentID}/questions/{questionID}/answer", h.submitAnswer)
	mux.HandleFunc("POST /api/v1/miniapp/lesson-enrollments/{enrollmentID}/questions/navigate", h.navigateQuestion)
	mux.HandleFunc("POST /api/v1/miniapp/lesson-enrollments/{enrollmentID}/complete", h.completeLesson)
}
