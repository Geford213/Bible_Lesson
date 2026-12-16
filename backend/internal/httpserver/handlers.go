package httpserver

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/auth"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/service"
)

const (
	readinessTimeout       = 2 * time.Second
	maxStaffLoginBodyBytes = 8 << 10
	maxStaffAdminBodyBytes = 16 << 10
	staffSessionCookieName = "staff_session"
	staffCSRFCookieName    = "staff_csrf"
	staffAuthCookiePath    = "/api/v1/staff/"
	// The SPA is served from /, so its JavaScript must be able to read this
	// double-submit token. The HttpOnly session cookie remains API-scoped.
	staffCSRFCookiePath = "/"
)

type databasePinger interface {
	Ping(context.Context) error
}

type CatalogAPI interface {
	ListCourses(context.Context) ([]domain.Course, error)
	GetCourse(context.Context, int64) (domain.Course, error)
	ListCourseLessons(context.Context, int64) ([]domain.Lesson, error)
	GetLessonDetail(context.Context, int64) (domain.LessonDetail, error)
	GetLessonDetailInCourse(context.Context, int64, int64) (domain.LessonDetail, error)
}

type StaffAuthAPI interface {
	Login(context.Context, string, string) (service.StaffLoginResult, error)
	AuthenticateSession(context.Context, string) (domain.StaffSessionIdentity, error)
	Logout(context.Context, string) error
}

type StaffMFAAuthAPI interface {
	MFAChallengeEmail(context.Context, string) (string, error)
	VerifyMFA(context.Context, string, string) (service.StaffLoginResult, error)
}

type staffSessionManagementAPI interface {
	ListSessions(context.Context, domain.StaffSessionIdentity, string) ([]domain.StaffSessionInfo, error)
	RevokeSession(context.Context, int64, int64, string) (bool, error)
	RevokeOtherSessions(context.Context, int64, string) (int64, error)
}

type StaffMFASelfManagementAPI interface {
	GetStaffMFAStatus(context.Context, int64) (domain.StaffMFAStatus, error)
	StartStaffMFADeviceRotation(context.Context, int64, [32]byte, string, string) (service.StaffMFADeviceRotationStart, error)
	CompleteStaffMFADeviceRotation(context.Context, int64, int64, [32]byte, string) ([]string, error)
	CancelStaffMFADeviceRotation(context.Context, int64, int64, [32]byte) error
	RotateStaffMFARecoveryCodes(context.Context, int64, [32]byte, string, string) ([]string, error)
}

type StaffReferralAPI interface {
	GetReferralCode(context.Context, int64) (domain.StaffReferralCode, error)
	GetOrCreateReferralCode(context.Context, int64) (domain.StaffReferralCode, error)
}

type TelegramBotUsernameProvider interface {
	GetBotUsername(context.Context) (string, error)
}

type StaffAuthoringAPI interface {
	ListCoursesForStaff(context.Context) ([]domain.Course, error)
	ListLessonsForStaffByCourseID(context.Context, int64) ([]domain.StaffLesson, error)
	ListQuestionsForStaffVersion(context.Context, int64) ([]domain.LessonQuestion, error)
	CreateDraftCourse(context.Context, domain.CreateCourseParams) (domain.Course, error)
	CreateDraftLesson(context.Context, domain.CreateLessonParams) (domain.Lesson, error)
	UpdateDraftLessonVersion(context.Context, int64, string, *string, int64) error
	CreateDraftRevision(context.Context, int64, int64) (domain.Lesson, error)
	CreateQuestion(context.Context, domain.CreateQuestionParams) (domain.LessonQuestion, error)
	ImportDraftLesson(context.Context, domain.ImportDraftLessonParams) (domain.Lesson, error)
	UpdateQuestion(context.Context, int64, domain.CreateQuestionParams, int64) (domain.LessonQuestion, error)
	PublishLessonVersion(context.Context, int64, int64) error
	PublishCourse(context.Context, int64, int64) error
}

type staffLoginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type staffMFAVerifyRequest struct {
	ChallengeToken string `json:"challenge_token"`
	Code           string `json:"code"`
}

type staffMFAChallengeResponse struct {
	MFARequired    bool   `json:"mfa_required"`
	MFAEnrollment  bool   `json:"mfa_enrollment"`
	ChallengeToken string `json:"challenge_token"`
	TOTPSecret     string `json:"totp_secret,omitempty"`
	TOTPUri        string `json:"totp_uri,omitempty"`
}

type staffMFAVerifyResponse struct {
	Staff         staffIdentityResponse `json:"staff"`
	RecoveryCodes []string              `json:"recovery_codes,omitempty"`
}

type staffCoursesResponse struct {
	Courses []domain.Course `json:"courses"`
}

type staffLessonsResponse struct {
	Lessons []domain.StaffLesson `json:"lessons"`
}

type staffQuestionsResponse struct {
	Questions []staffQuestionResponse `json:"questions"`
}

type staffQuestionResponse struct {
	ID                  int64                         `json:"id"`
	LessonVersionID     int64                         `json:"lesson_version_id"`
	QuestionNumber      int                           `json:"question_number"`
	Prompt              string                        `json:"prompt"`
	ExpectedAnswer      string                        `json:"expected_answer"`
	AnswerType          string                        `json:"answer_type"`
	ExpectedExplanation *string                       `json:"expected_explanation,omitempty"`
	Note                *string                       `json:"note,omitempty"`
	Criteria            []domain.QuestionCriterion    `json:"criteria"`
	Options             []staffQuestionOptionResponse `json:"options"`
	CommonMistakes      []domain.CommonMistake        `json:"common_mistakes"`
	BiblePassages       []domain.BiblePassage         `json:"bible_passages"`
	CreatedAt           time.Time                     `json:"created_at"`
	UpdatedAt           time.Time                     `json:"updated_at"`
}

type staffQuestionOptionResponse struct {
	ID        int64  `json:"id"`
	Key       string `json:"key"`
	Text      string `json:"text"`
	IsCorrect bool   `json:"is_correct"`
}

type staffCreateDraftCourseRequest struct {
	Slug        string  `json:"slug"`
	Title       string  `json:"title"`
	Description *string `json:"description"`
}

type staffCreateDraftLessonRequest struct {
	Title       string  `json:"title"`
	Description *string `json:"description"`
}

type staffUpdateDraftLessonVersionRequest struct {
	Title       string  `json:"title"`
	Description *string `json:"description"`
}

type staffCreateDraftRevisionRequest struct{}

type staffPublishLessonVersionRequest struct{}

type staffPublishCourseRequest struct{}

type staffDraftRevisionResponse struct {
	ID              int64   `json:"id"`
	CourseID        int64   `json:"course_id"`
	CourseTitle     string  `json:"course_title"`
	Position        int     `json:"position"`
	LessonVersionID int64   `json:"lesson_version_id"`
	VersionNumber   int     `json:"version_number"`
	VersionStatus   string  `json:"version_status"`
	Title           string  `json:"title"`
	Description     *string `json:"description,omitempty"`
	QuestionCount   int     `json:"question_count"`
}

type staffCreateQuestionRequest struct {
	QuestionNumber      int                             `json:"question_number"`
	Prompt              string                          `json:"prompt"`
	ExpectedAnswer      string                          `json:"expected_answer"`
	AnswerType          string                          `json:"answer_type"`
	ExpectedExplanation *string                         `json:"expected_explanation"`
	Note                *string                         `json:"note"`
	Criteria            []domain.QuestionCriterionInput `json:"criteria"`
	Options             []domain.QuestionOptionInput    `json:"options"`
	CommonMistakes      []domain.CommonMistake          `json:"common_mistakes"`
	BiblePassages       []domain.BiblePassageInput      `json:"bible_passages"`
}

type staffCreatedQuestionResponse struct {
	ID              int64     `json:"id"`
	LessonVersionID int64     `json:"lesson_version_id"`
	QuestionNumber  int       `json:"question_number"`
	AnswerType      string    `json:"answer_type"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

type staffUpdatedQuestionResponse struct {
	ID              int64     `json:"id"`
	LessonVersionID int64     `json:"lesson_version_id"`
	QuestionNumber  int       `json:"question_number"`
	AnswerType      string    `json:"answer_type"`
	UpdatedAt       time.Time `json:"updated_at"`
}

type staffIdentityResponse struct {
	ID                 int64    `json:"id"`
	DisplayName        string   `json:"display_name"`
	Email              string   `json:"email"`
	Roles              []string `json:"roles"`
	MustChangePassword bool     `json:"must_change_password"`
}

type staffLoginResponse struct {
	Staff staffIdentityResponse `json:"staff"`
}

type staffMeResponse struct {
	Staff     staffIdentityResponse `json:"staff"`
	ExpiresAt time.Time             `json:"expires_at"`
}

type staffSessionsResponse struct {
	Sessions []domain.StaffSessionInfo `json:"sessions"`
}

type staffRevokeOthersResponse struct {
	RevokedCount int64 `json:"revoked_count"`
}

type staffSessionContextKey struct{}

type healthResponse struct {
	Status string `json:"status"`
}

type handlers struct {
	database            databasePinger
	logger              *slog.Logger
	catalog             CatalogAPI
	staffAuth           StaffAuthAPI
	authoring           StaffAuthoringAPI
	management          StaffManagementAPI
	conversations       ConversationAPI
	staffTelegram       StaffTelegramAPI
	courseLearning      CuratorLearningAPI
	staffReferral       StaffReferralAPI
	botUsernameProvider TelegramBotUsernameProvider
	cookieSecure        bool
	loginLimiter        StaffLoginRateLimiter
	staffActionLimiter  StaffSensitiveActionRateLimiter
	websocketLimiter    *staffWebSocketLimiter
}

// NewHandler собирает публичные маршруты и сохраняет обратную совместимость тестов.
func NewHandler(database databasePinger, logger *slog.Logger, catalogs ...CatalogAPI) http.Handler {
	var catalog CatalogAPI
	if len(catalogs) > 0 {
		catalog = catalogs[0]
	}
	return newHandler(database, logger, catalog, nil, nil, false, newStaffLoginLimiter())
}

// NewHandlerWithStaffAuth adds staff login/logout endpoints. Production should keep cookieSecure enabled.
func NewHandlerWithStaffAuth(database databasePinger, logger *slog.Logger, catalog CatalogAPI, staffAuth StaffAuthAPI, cookieSecure bool) http.Handler {
	return newHandler(database, logger, catalog, staffAuth, nil, cookieSecure, newStaffLoginLimiter())
}

// NewHandlerWithStaffAuthAndLoginLimiter configures staff authentication with a shared login limiter.
func NewHandlerWithStaffAuthAndLoginLimiter(database databasePinger, logger *slog.Logger, catalog CatalogAPI, staffAuth StaffAuthAPI, limiter StaffLoginRateLimiter, cookieSecure bool) http.Handler {
	return newHandler(database, logger, catalog, staffAuth, nil, cookieSecure, limiter)
}

// NewHandlerWithStaffAuthAndAuthoringAndLoginLimiter enables the first protected staff authoring operation.
func NewHandlerWithStaffAuthAndAuthoringAndLoginLimiter(database databasePinger, logger *slog.Logger, catalog CatalogAPI, staffAuth StaffAuthAPI, authoring StaffAuthoringAPI, limiter StaffLoginRateLimiter, cookieSecure bool) http.Handler {
	return newHandler(database, logger, catalog, staffAuth, authoring, cookieSecure, limiter)
}

func newHandler(database databasePinger, logger *slog.Logger, catalog CatalogAPI, staffAuth StaffAuthAPI, authoring StaffAuthoringAPI, cookieSecure bool, limiter StaffLoginRateLimiter) http.Handler {
	return newHandlerWithManagement(database, logger, catalog, staffAuth, authoring, nil, cookieSecure, limiter)
}

// NewHandlerWithStaffAuthAndAuthoringAndManagementAndLoginLimiterAndConversations configures the protected curator conversation API.
func NewHandlerWithStaffAuthAndAuthoringAndManagementAndLoginLimiterAndConversations(database databasePinger, logger *slog.Logger, catalog CatalogAPI, staffAuth StaffAuthAPI, authoring StaffAuthoringAPI, management StaffManagementAPI, conversations ConversationAPI, limiter StaffLoginRateLimiter, cookieSecure bool) http.Handler {
	return newHandlerWithManagementAndConversations(database, logger, catalog, staffAuth, authoring, management, conversations, cookieSecure, limiter)
}

// NewHandlerWithStaffAuthAndAuthoringAndManagementAndLoginLimiterAndConversationsAndTelegram adds the curator Telegram endpoints.
func NewHandlerWithStaffAuthAndAuthoringAndManagementAndLoginLimiterAndConversationsAndTelegram(database databasePinger, logger *slog.Logger, catalog CatalogAPI, staffAuth StaffAuthAPI, authoring StaffAuthoringAPI, management StaffManagementAPI, conversations ConversationAPI, staffTelegram StaffTelegramAPI, limiter StaffLoginRateLimiter, cookieSecure bool) http.Handler {
	return newHandlerWithManagementAndConversationsAndTelegram(database, logger, catalog, staffAuth, authoring, management, conversations, staffTelegram, cookieSecure, limiter)
}

// NewHandlerWithStaffAuthAndAuthoringAndManagementAndLoginLimiterAndConversationsAndTelegramAndCourseLearning
// registers curator course review endpoints in the existing protected staff namespace.
func NewHandlerWithStaffAuthAndAuthoringAndManagementAndLoginLimiterAndConversationsAndTelegramAndCourseLearning(
	database databasePinger,
	logger *slog.Logger,
	catalog CatalogAPI,
	staffAuth StaffAuthAPI,
	authoring StaffAuthoringAPI,
	management StaffManagementAPI,
	conversations ConversationAPI,
	staffTelegram StaffTelegramAPI,
	courseLearning CuratorLearningAPI,
	limiter StaffLoginRateLimiter,
	cookieSecure bool,
) http.Handler {
	return newHandlerWithManagementAndConversationsAndTelegramAndCourseLearning(
		database, logger, catalog, staffAuth, authoring, management,
		conversations, staffTelegram, courseLearning, cookieSecure, limiter,
	)
}

// NewHandlerWith...AndReferralLinks adds the curator-owned deep link endpoint.
func NewHandlerWithStaffAuthAndAuthoringAndManagementAndLoginLimiterAndConversationsAndTelegramAndCourseLearningAndReferralLinks(
	database databasePinger,
	logger *slog.Logger,
	catalog CatalogAPI,
	staffAuth StaffAuthAPI,
	authoring StaffAuthoringAPI,
	management StaffManagementAPI,
	conversations ConversationAPI,
	staffTelegram StaffTelegramAPI,
	courseLearning CuratorLearningAPI,
	staffReferral StaffReferralAPI,
	botUsernameProvider TelegramBotUsernameProvider,
	limiter StaffLoginRateLimiter,
	cookieSecure bool,
	sensitiveActionLimiters ...StaffSensitiveActionRateLimiter,
) http.Handler {
	return newHandlerWithManagementAndConversationsAndTelegramAndCourseLearningAndReferralLinks(
		database, logger, catalog, staffAuth, authoring, management,
		conversations, staffTelegram, courseLearning, staffReferral, botUsernameProvider, cookieSecure, limiter,
		sensitiveActionLimiters...,
	)
}

// NewHandlerWithStaffAuthAndAuthoringAndManagementAndLoginLimiter configures the production staff API.
func NewHandlerWithStaffAuthAndAuthoringAndManagementAndLoginLimiter(database databasePinger, logger *slog.Logger, catalog CatalogAPI, staffAuth StaffAuthAPI, authoring StaffAuthoringAPI, management StaffManagementAPI, limiter StaffLoginRateLimiter, cookieSecure bool) http.Handler {
	return newHandlerWithManagement(database, logger, catalog, staffAuth, authoring, management, cookieSecure, limiter)
}

func newHandlerWithManagement(database databasePinger, logger *slog.Logger, catalog CatalogAPI, staffAuth StaffAuthAPI, authoring StaffAuthoringAPI, management StaffManagementAPI, cookieSecure bool, limiter StaffLoginRateLimiter) http.Handler {
	return newHandlerWithManagementAndConversations(database, logger, catalog, staffAuth, authoring, management, nil, cookieSecure, limiter)
}

func newHandlerWithManagementAndConversations(database databasePinger, logger *slog.Logger, catalog CatalogAPI, staffAuth StaffAuthAPI, authoring StaffAuthoringAPI, management StaffManagementAPI, conversations ConversationAPI, cookieSecure bool, limiter StaffLoginRateLimiter) http.Handler {
	return newHandlerWithManagementAndConversationsAndTelegram(database, logger, catalog, staffAuth, authoring, management, conversations, nil, cookieSecure, limiter)
}

func newHandlerWithManagementAndConversationsAndTelegram(database databasePinger, logger *slog.Logger, catalog CatalogAPI, staffAuth StaffAuthAPI, authoring StaffAuthoringAPI, management StaffManagementAPI, conversations ConversationAPI, staffTelegram StaffTelegramAPI, cookieSecure bool, limiter StaffLoginRateLimiter) http.Handler {
	return newHandlerWithManagementAndConversationsAndTelegramAndCourseLearning(
		database, logger, catalog, staffAuth, authoring, management,
		conversations, staffTelegram, nil, cookieSecure, limiter,
	)
}

func newHandlerWithManagementAndConversationsAndTelegramAndCourseLearning(database databasePinger, logger *slog.Logger, catalog CatalogAPI, staffAuth StaffAuthAPI, authoring StaffAuthoringAPI, management StaffManagementAPI, conversations ConversationAPI, staffTelegram StaffTelegramAPI, courseLearning CuratorLearningAPI, cookieSecure bool, limiter StaffLoginRateLimiter) http.Handler {
	return newHandlerWithManagementAndConversationsAndTelegramAndCourseLearningAndReferralLinks(
		database, logger, catalog, staffAuth, authoring, management,
		conversations, staffTelegram, courseLearning, nil, nil, cookieSecure, limiter,
	)
}

func newHandlerWithManagementAndConversationsAndTelegramAndCourseLearningAndReferralLinks(
	database databasePinger,
	logger *slog.Logger,
	catalog CatalogAPI,
	staffAuth StaffAuthAPI,
	authoring StaffAuthoringAPI,
	management StaffManagementAPI,
	conversations ConversationAPI,
	staffTelegram StaffTelegramAPI,
	courseLearning CuratorLearningAPI,
	staffReferral StaffReferralAPI,
	botUsernameProvider TelegramBotUsernameProvider,
	cookieSecure bool,
	limiter StaffLoginRateLimiter,
	sensitiveActionLimiters ...StaffSensitiveActionRateLimiter,
) http.Handler {
	if logger == nil {
		logger = slog.Default()
	}
	if limiter == nil {
		limiter = newStaffLoginLimiter()
	}
	var staffActionLimiter StaffSensitiveActionRateLimiter = newStaffSensitiveActionLimiter()
	if len(sensitiveActionLimiters) > 0 && sensitiveActionLimiters[0] != nil {
		staffActionLimiter = sensitiveActionLimiters[0]
	}
	h := handlers{
		database: database, logger: logger, catalog: catalog,
		staffAuth: staffAuth, authoring: authoring, management: management,
		conversations: conversations, staffTelegram: staffTelegram, courseLearning: courseLearning,
		staffReferral: staffReferral, botUsernameProvider: botUsernameProvider,
		cookieSecure: cookieSecure, loginLimiter: limiter,
		staffActionLimiter: staffActionLimiter,
		websocketLimiter:   newStaffWebSocketLimiter(),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health/live", h.live)
	mux.HandleFunc("GET /health/ready", h.ready)
	if h.catalog != nil {
		mux.HandleFunc("GET /api/v1/courses", h.listCourses)
		mux.HandleFunc("GET /api/v1/courses/{courseID}", h.getCourse)
		mux.HandleFunc("GET /api/v1/courses/{courseID}/lessons", h.listCourseLessons)
		mux.HandleFunc("GET /api/v1/courses/{courseID}/lessons/{lessonID}", h.getLessonInCourse)
		mux.HandleFunc("GET /api/v1/lessons/{lessonID}", h.getLesson)
	}
	if h.staffAuth != nil {
		mux.Handle("POST /api/v1/staff/auth/login", h.staffAuditAttemptMiddleware("staff.auth.login", http.HandlerFunc(h.staffLogin)))
		mux.Handle("POST /api/v1/staff/auth/mfa/verify", h.staffAuditAttemptMiddleware("staff.auth.mfa.verify", http.HandlerFunc(h.staffMFAVerify)))
		mux.Handle("GET /api/v1/staff/auth/me", h.staffSessionMiddleware(http.HandlerFunc(h.staffMe)))
		mux.Handle("POST /api/v1/staff/auth/password", h.staffSessionMiddleware(h.staffSensitiveActionMiddleware(staffActionCredentialReset, http.HandlerFunc(h.staffChangePassword))))
		mux.Handle("GET /api/v1/staff/auth/mfa/status", h.staffSessionMiddleware(http.HandlerFunc(h.staffMFASecurityStatus)))
		mux.Handle("POST /api/v1/staff/auth/mfa/device/rotation/start", h.staffSessionMiddleware(h.staffSensitiveActionMiddleware(staffActionMFASecurity, http.HandlerFunc(h.staffMFADeviceRotationStart))))
		mux.Handle("POST /api/v1/staff/auth/mfa/device/rotation/complete", h.staffSessionMiddleware(h.staffSensitiveActionMiddleware(staffActionMFASecurity, http.HandlerFunc(h.staffMFADeviceRotationComplete))))
		mux.Handle("POST /api/v1/staff/auth/mfa/device/rotation/cancel", h.staffSessionMiddleware(h.staffSensitiveActionMiddleware(staffActionMFASecurity, http.HandlerFunc(h.staffMFADeviceRotationCancel))))
		mux.Handle("POST /api/v1/staff/auth/mfa/recovery-codes/rotate", h.staffSessionMiddleware(h.staffSensitiveActionMiddleware(staffActionMFASecurity, http.HandlerFunc(h.staffMFARecoveryCodesRotate))))
		mux.Handle("GET /api/v1/staff/auth/sessions", h.staffSessionMiddleware(http.HandlerFunc(h.staffListSessions)))
		mux.Handle("DELETE /api/v1/staff/auth/sessions/{sessionID}", h.staffSessionMiddleware(h.staffSensitiveActionMiddleware(staffActionSessionControl, http.HandlerFunc(h.staffRevokeSession))))
		mux.Handle("POST /api/v1/staff/auth/sessions/revoke-others", h.staffSessionMiddleware(h.staffSensitiveActionMiddleware(staffActionSessionControl, http.HandlerFunc(h.staffRevokeOtherSessions))))
		mux.Handle("POST /api/v1/staff/auth/logout", h.staffAuditAttemptMiddleware("staff.auth.logout", http.HandlerFunc(h.staffLogout)))
		// All future staff data routes must be registered on this subrouter.
		// The whole namespace is protected, so route handlers cannot accidentally bypass auth/CSRF.
		staffAdminMux := http.NewServeMux()
		staffAdminMux.HandleFunc("GET /api/v1/staff/admin/audit-events", h.staffListAuditEvents)
		if h.authoring != nil {
			staffAdminMux.Handle("POST /api/v1/staff/admin/import/docx/preview", h.staffSensitiveActionMiddleware(staffActionContentWrite, http.HandlerFunc(h.staffPreviewDOCX)))
			staffAdminMux.Handle("POST /api/v1/staff/admin/courses/{courseID}/import/docx", h.staffSensitiveActionMiddleware(staffActionContentWrite, http.HandlerFunc(h.staffImportDOCX)))
			staffAdminMux.Handle("POST /api/v1/staff/admin/staff/{staffID}/roles", h.staffSensitiveActionMiddleware(staffActionAccessControl, http.HandlerFunc(h.staffAssignRole)))
			staffAdminMux.Handle("DELETE /api/v1/staff/admin/staff/{staffID}/roles/{roleCode}", h.staffSensitiveActionMiddleware(staffActionAccessControl, http.HandlerFunc(h.staffRevokeRole)))
			staffAdminMux.HandleFunc("GET /api/v1/staff/admin/courses", h.staffListCourses)
			staffAdminMux.HandleFunc("GET /api/v1/staff/admin/courses/{courseID}/lessons", h.staffListLessonsForCourse)
			staffAdminMux.HandleFunc("GET /api/v1/staff/admin/lesson-versions/{versionID}/questions", h.staffListQuestionsForVersion)
			staffAdminMux.Handle("POST /api/v1/staff/admin/courses", h.staffSensitiveActionMiddleware(staffActionContentWrite, http.HandlerFunc(h.staffCreateDraftCourse)))
			staffAdminMux.Handle("POST /api/v1/staff/admin/courses/{courseID}/lessons", h.staffSensitiveActionMiddleware(staffActionContentWrite, http.HandlerFunc(h.staffCreateDraftLesson)))
			staffAdminMux.Handle("PUT /api/v1/staff/admin/lesson-versions/{versionID}", h.staffSensitiveActionMiddleware(staffActionContentWrite, http.HandlerFunc(h.staffUpdateDraftLessonVersion)))
			staffAdminMux.Handle("POST /api/v1/staff/admin/courses/{courseID}/publish", h.staffSensitiveActionMiddleware(staffActionContentPublish, http.HandlerFunc(h.staffPublishCourse)))
			staffAdminMux.Handle("POST /api/v1/staff/admin/lessons/{lessonID}/revisions", h.staffSensitiveActionMiddleware(staffActionContentWrite, http.HandlerFunc(h.staffCreateDraftRevision)))
			staffAdminMux.Handle("POST /api/v1/staff/admin/lesson-versions/{versionID}/questions", h.staffSensitiveActionMiddleware(staffActionContentWrite, http.HandlerFunc(h.staffCreateQuestion)))
			staffAdminMux.Handle("PUT /api/v1/staff/admin/lesson-versions/{versionID}/questions/{questionID}", h.staffSensitiveActionMiddleware(staffActionContentWrite, http.HandlerFunc(h.staffUpdateQuestion)))
			staffAdminMux.Handle("POST /api/v1/staff/admin/lesson-versions/{versionID}/publish", h.staffSensitiveActionMiddleware(staffActionContentPublish, http.HandlerFunc(h.staffPublishLessonVersion)))
		}
		if h.management != nil {
			staffAdminMux.HandleFunc("GET /api/v1/staff/admin/staff", h.staffListAccounts)
			staffAdminMux.Handle("POST /api/v1/staff/admin/staff", h.staffSensitiveActionMiddleware(staffActionAccountCreate, http.HandlerFunc(h.staffCreateAccount)))
			staffAdminMux.Handle("PATCH /api/v1/staff/admin/staff/{staffID}/status", h.staffSensitiveActionMiddleware(staffActionAccessControl, http.HandlerFunc(h.staffSetAccountStatus)))
			staffAdminMux.Handle("POST /api/v1/staff/admin/staff/{staffID}/reset-password", h.staffSensitiveActionMiddleware(staffActionCredentialReset, http.HandlerFunc(h.staffResetPassword)))
			staffAdminMux.Handle("POST /api/v1/staff/admin/staff/{staffID}/reset-mfa", h.staffSensitiveActionMiddleware(staffActionCredentialReset, http.HandlerFunc(h.staffResetMFA)))
			staffAdminMux.HandleFunc("GET /api/v1/staff/admin/students", h.staffListStudents)
			staffAdminMux.Handle("PUT /api/v1/staff/admin/students/{studentID}/curator", h.staffSensitiveActionMiddleware(staffActionStudentAssign, http.HandlerFunc(h.staffAssignStudentCurator)))
			staffAdminMux.Handle("DELETE /api/v1/staff/admin/students/{studentID}/curator", h.staffSensitiveActionMiddleware(staffActionStudentAssign, http.HandlerFunc(h.staffEndStudentCuratorAssignment)))
		}
		mux.Handle("/api/v1/staff/admin/", h.staffAdminMiddleware(staffAdminMux))
		if h.conversations != nil {
			staffConversationMux := http.NewServeMux()
			staffConversationMux.HandleFunc("GET /api/v1/staff/conversations", h.staffListConversations)
			staffConversationMux.HandleFunc("GET /api/v1/staff/conversations/unread", h.staffConversationUnreadCount)
			staffConversationMux.HandleFunc("GET /api/v1/staff/conversations/events", h.staffConversationEvents)
			staffConversationMux.HandleFunc("GET /api/v1/staff/conversations/{conversationID}/messages", h.staffListConversationMessages)
			staffConversationMux.HandleFunc("POST /api/v1/staff/conversations/{conversationID}/messages", h.staffSendConversationMessage)
			staffConversationMux.HandleFunc("POST /api/v1/staff/conversations/{conversationID}/read", h.staffMarkConversationRead)
			protectedConversations := h.staffCuratorMiddleware(staffConversationMux)
			mux.Handle("/api/v1/staff/conversations", protectedConversations)
			mux.Handle("/api/v1/staff/conversations/", protectedConversations)
		}
		if h.conversations != nil || h.management != nil {
			staffStudentMux := http.NewServeMux()
			if h.conversations != nil {
				staffStudentMux.HandleFunc("POST /api/v1/staff/students/{studentID}/conversation", h.staffEnsureStudentConversation)
			}
			if h.management != nil {
				staffStudentMux.Handle("PUT /api/v1/staff/students/{studentID}/label", h.staffSensitiveActionMiddleware(staffActionStudentData, http.HandlerFunc(h.staffSetStudentLabel)))
			}
			mux.Handle("/api/v1/staff/students/", h.staffCuratorOrAdminMiddleware(staffStudentMux))
		}
		if h.courseLearning != nil {
			staffCourseLearningMux := http.NewServeMux()
			staffCourseLearningMux.HandleFunc("GET /api/v1/staff/course-learning/review-queue", h.staffCuratorReviewQueue)
			if h.management != nil {
				// The existing staff student projection is assignment-scoped for
				// curators and global for administrators; it now includes active course progress.
				staffCourseLearningMux.HandleFunc("GET /api/v1/staff/course-learning/students", h.staffListStudents)
			}
			staffCourseLearningMux.HandleFunc("GET /api/v1/staff/course-learning/students/{studentID}/courses/{courseEnrollmentID}/lessons", h.staffCuratorCourseLessons)
			staffCourseLearningMux.HandleFunc("GET /api/v1/staff/course-learning/students/{studentID}/courses/{courseEnrollmentID}/lessons/{lessonID}/answers", h.staffCuratorLessonAnswers)
			staffCourseLearningMux.Handle("POST /api/v1/staff/course-learning/attempts/{attemptID}/review", h.staffSensitiveActionMiddleware(staffActionContentReview, http.HandlerFunc(h.staffCuratorReviewAttempt)))
			mux.Handle("/api/v1/staff/course-learning/", h.staffCourseLearningMiddleware(staffCourseLearningMux))
		}
		if h.staffReferral != nil {
			staffReferralMux := http.NewServeMux()
			staffReferralMux.HandleFunc("GET /api/v1/staff/referral-link", h.staffReferralLink)
			staffReferralMux.Handle("POST /api/v1/staff/referral-link", h.staffSensitiveActionMiddleware(staffActionReferralLink, http.HandlerFunc(h.staffCreateReferralLink)))
			mux.Handle("/api/v1/staff/referral-link", h.staffCuratorMiddleware(staffReferralMux))
		}
		if h.staffTelegram != nil {
			staffTelegramMux := http.NewServeMux()
			staffTelegramMux.HandleFunc("GET /api/v1/staff/telegram/status", h.staffTelegramStatus)
			staffTelegramMux.HandleFunc("GET /api/v1/staff/telegram/notifications", h.staffTelegramNotifications)
			staffTelegramMux.HandleFunc("GET /api/v1/staff/telegram/preferences", h.staffTelegramPreferences)
			staffTelegramMux.HandleFunc("PUT /api/v1/staff/telegram/preferences", h.staffTelegramPreferences)
			staffTelegramMux.Handle("POST /api/v1/staff/telegram/link-token", h.staffSensitiveActionMiddleware(staffActionTelegramLink, http.HandlerFunc(h.staffTelegramLinkToken)))
			mux.Handle("/api/v1/staff/telegram/", h.staffNotificationMiddleware(staffTelegramMux))
		}
	}
	return securityHeaders(mux)
}

func (h handlers) staffLogin(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	if !sameOrigin(r) {
		writeJSON(w, http.StatusForbidden, apiErrorResponse{Error: "origin_not_allowed"})
		return
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeJSON(w, http.StatusUnsupportedMediaType, apiErrorResponse{Error: "content_type_must_be_json"})
		return
	}

	var input staffLoginRequest
	if err := decodeJSONBody(w, r, &input); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeJSON(w, http.StatusRequestEntityTooLarge, apiErrorResponse{Error: "request_too_large"})
		} else {
			writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_request"})
		}
		return
	}

	if h.loginLimiter == nil {
		h.logger.Error("ограничитель попыток входа не настроен")
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
		return
	}
	finish, retryAfter, allowed, limitErr := beginStaffPasswordAuthenticationAttempt(
		r.Context(), h.loginLimiter, loginClientIP(r), input.Email,
	)
	if limitErr != nil {
		h.logger.Error("ограничитель попыток входа недоступен", "error", limitErr)
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
		return
	}
	if !allowed {
		w.Header().Set("Retry-After", formatRetryAfter(retryAfter))
		writeJSON(w, http.StatusTooManyRequests, apiErrorResponse{Error: "rate_limited"})
		return
	}
	completed := false
	complete := func(outcome StaffLoginAttemptOutcome) bool {
		if completed {
			return true
		}
		completed = true
		if err := finish(outcome); err != nil {
			h.logger.Error("не удалось завершить учёт попытки входа", "error", err)
			writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
			return false
		}
		return true
	}
	defer func() {
		if !completed {
			if err := finish(LoginOutcomeNeutral); err != nil {
				h.logger.Error("не удалось освободить резерв попытки входа", "error", err)
			}
		}
	}()

	if !waitForStaffAuthenticationDelay(r.Context(), retryAfter) {
		_ = complete(LoginOutcomeNeutral)
		return
	}

	result, err := h.staffAuth.Login(r.Context(), input.Email, input.Password)
	if errors.Is(err, service.ErrInvalidStaffCredentials) {
		if !complete(LoginOutcomeFailure) {
			return
		}
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "invalid_credentials"})
		return
	}
	if errors.Is(err, domain.ErrConflict) {
		if !complete(LoginOutcomeNeutral) {
			return
		}
		w.Header().Set("Retry-After", "10")
		writeJSON(w, http.StatusTooManyRequests, apiErrorResponse{Error: "rate_limited"})
		return
	}
	if err != nil {
		if !complete(LoginOutcomeNeutral) {
			return
		}
		h.logger.Error("ошибка входа сотрудника", "error", err)
		writeJSON(w, http.StatusInternalServerError, apiErrorResponse{Error: "internal_error"})
		return
	}
	if _, supportsMFA := h.staffAuth.(StaffMFAAuthAPI); !supportsMFA {
		if !complete(LoginOutcomeNeutral) {
			return
		}
		h.logger.Error("MFA-совместимый сервис авторизации не настроен")
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
		return
	}
	if result.MFARequired {
		if result.MFAChallengeToken == "" || result.SessionToken != "" || result.CSRFToken != "" ||
			(result.MFAEnrollment && (result.TOTPSecret == "" || !strings.HasPrefix(result.TOTPUri, "otpauth://totp/"))) {
			if !complete(LoginOutcomeNeutral) {
				return
			}
			h.logger.Error("сервис авторизации вернул неполный MFA challenge")
			writeJSON(w, http.StatusInternalServerError, apiErrorResponse{Error: "internal_error"})
			return
		}
		// A password-authenticated challenge is not a failed login. Wrong
		// second-factor codes are counted by the shared limiter in staffMFAVerify.
		if !complete(LoginOutcomeNeutral) {
			return
		}
		writeJSON(w, http.StatusOK, staffMFAChallengeResponse{
			MFARequired: true, MFAEnrollment: result.MFAEnrollment,
			ChallengeToken: result.MFAChallengeToken, TOTPSecret: result.TOTPSecret, TOTPUri: result.TOTPUri,
		})
		return
	}
	if !result.MFARequired {
		if !complete(LoginOutcomeNeutral) {
			return
		}
		h.logger.Error("MFA-совместимый сервис авторизации не запросил второй фактор")
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
		return
	}
	if result.SessionToken == "" || result.CSRFToken == "" || !result.ExpiresAt.After(time.Now()) {
		if !complete(LoginOutcomeNeutral) {
			return
		}
		h.logger.Error("сервис авторизации вернул неполные данные сессии")
		writeJSON(w, http.StatusInternalServerError, apiErrorResponse{Error: "internal_error"})
		return
	}
	if !complete(LoginOutcomeSuccess) {
		return
	}

	setStaffAuthCookies(w, result.SessionToken, result.CSRFToken, result.ExpiresAt, h.cookieSecure)
	writeJSON(w, http.StatusOK, staffLoginResponse{Staff: staffIdentityResponse{
		ID: result.StaffID, DisplayName: result.DisplayName, Email: result.Email,
		Roles: result.Roles, MustChangePassword: result.MustChangePassword,
	}})
}

func (h handlers) staffMFAVerify(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	if !sameOrigin(r) {
		writeJSON(w, http.StatusForbidden, apiErrorResponse{Error: "origin_not_allowed"})
		return
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeJSON(w, http.StatusUnsupportedMediaType, apiErrorResponse{Error: "content_type_must_be_json"})
		return
	}
	var input staffMFAVerifyRequest
	if err := decodeJSONBody(w, r, &input); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeJSON(w, http.StatusRequestEntityTooLarge, apiErrorResponse{Error: "request_too_large"})
		} else {
			writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_request"})
		}
		return
	}
	if len(input.ChallengeToken) != 43 || strings.TrimSpace(input.Code) == "" || len(input.Code) > 64 {
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_request"})
		return
	}
	mfaAPI, ok := h.staffAuth.(StaffMFAAuthAPI)
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
		return
	}
	if h.loginLimiter == nil {
		h.logger.Error("ограничитель MFA не настроен")
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
		return
	}

	stagedLimiter, ok := h.loginLimiter.(staffMFAStagedRateLimiter)
	if !ok {
		h.logger.Error("двухэтапный MFA rate limiter не настроен")
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
		return
	}
	clientIP := loginClientIP(r)
	ipFinish, ipRetryAfter, ipAllowed, limitErr := stagedLimiter.BeginMFAIPOnly(r.Context(), clientIP)
	if limitErr != nil {
		h.logger.Error("предварительный IP-лимитер MFA недоступен", "error", limitErr)
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
		return
	}
	if !ipAllowed {
		w.Header().Set("Retry-After", formatRetryAfter(ipRetryAfter))
		writeJSON(w, http.StatusTooManyRequests, apiErrorResponse{Error: "rate_limited"})
		return
	}

	ipCompleted := false
	var accountFinish func(StaffLoginAttemptOutcome) error
	accountCompleted := false
	finishAttempt := func(outcome StaffLoginAttemptOutcome) error {
		var firstErr error
		if accountFinish != nil && !accountCompleted {
			accountCompleted = true
			if err := accountFinish(outcome); err != nil {
				firstErr = err
			}
		}
		if !ipCompleted {
			ipCompleted = true
			if err := ipFinish(outcome); firstErr == nil && err != nil {
				firstErr = err
			}
		}
		return firstErr
	}
	defer func() {
		if !ipCompleted || (accountFinish != nil && !accountCompleted) {
			if err := finishAttempt(LoginOutcomeNeutral); err != nil {
				h.logger.Error("не удалось освободить MFA rate-limit reservation", "error", err)
			}
		}
	}()

	// The IP reservation protects this lookup, including unknown/expired challenges.
	// A caller-controlled challenge token is never used as an account identity.
	limiterIdentity := ""
	email, identityErr := mfaAPI.MFAChallengeEmail(r.Context(), input.ChallengeToken)
	switch {
	case identityErr == nil && strings.TrimSpace(email) != "":
		limiterIdentity = strings.ToLower(strings.TrimSpace(email))
	case errors.Is(identityErr, service.ErrInvalidMFACode):
		// Unknown/expired challenge is constrained by the preliminary IP bucket.
	case identityErr != nil:
		_ = finishAttempt(LoginOutcomeNeutral)
		h.logger.Error("не удалось определить владельца MFA challenge", "error", identityErr)
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
		return
	default:
		_ = finishAttempt(LoginOutcomeNeutral)
		h.logger.Error("сервис MFA вернул пустой идентификатор владельца challenge")
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
		return
	}

	recoveryCode := service.IsStaffMFARecoveryCode(input.Code)
	var retryAfter time.Duration
	if limiterIdentity != "" {
		reservedFinish, accountRetryAfter, allowed, reserveErr := stagedLimiter.BeginMFAAccountAuthentication(
			r.Context(), clientIP, limiterIdentity, recoveryCode,
		)
		retryAfter = accountRetryAfter
		if reserveErr != nil {
			_ = finishAttempt(LoginOutcomeNeutral)
			h.logger.Error("account-level MFA rate limiter недоступен", "error", reserveErr)
			writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
			return
		}
		if !allowed {
			_ = finishAttempt(LoginOutcomeNeutral)
			w.Header().Set("Retry-After", formatRetryAfter(retryAfter))
			writeJSON(w, http.StatusTooManyRequests, apiErrorResponse{Error: "rate_limited"})
			return
		}
		accountFinish = reservedFinish
	}
	if !waitForStaffAuthenticationDelay(r.Context(), retryAfter) {
		_ = finishAttempt(LoginOutcomeNeutral)
		return
	}

	var result service.StaffLoginResult
	if deviceAPI, ok := mfaAPI.(interface {
		VerifyMFAWithDevice(context.Context, string, string, string, string) (service.StaffLoginResult, error)
	}); ok {
		result, err = deviceAPI.VerifyMFAWithDevice(
			r.Context(), input.ChallengeToken, input.Code,
			normalizeStaffUserAgent(r.UserAgent()), clientIP,
		)
	} else {
		result, err = mfaAPI.VerifyMFA(r.Context(), input.ChallengeToken, input.Code)
	}
	if errors.Is(err, service.ErrInvalidMFACode) {
		if finishErr := finishAttempt(LoginOutcomeFailure); finishErr != nil {
			h.logger.Error("не удалось учесть неудачную проверку MFA", "error", finishErr)
			writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
			return
		}
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "invalid_mfa_code"})
		return
	}
	if err != nil {
		_ = finishAttempt(LoginOutcomeNeutral)
		h.logger.Error("ошибка подтверждения MFA сотрудника", "error", err)
		writeJSON(w, http.StatusInternalServerError, apiErrorResponse{Error: "internal_error"})
		return
	}
	if result.StaffID <= 0 || result.SessionToken == "" || result.CSRFToken == "" ||
		!result.ExpiresAt.After(time.Now()) {
		_ = finishAttempt(LoginOutcomeNeutral)
		h.logger.Error("сервис MFA вернул неполные данные сессии")
		writeJSON(w, http.StatusInternalServerError, apiErrorResponse{Error: "internal_error"})
		return
	}
	if finishErr := finishAttempt(LoginOutcomeSuccess); finishErr != nil {
		h.logger.Error("не удалось завершить учёт успешной проверки MFA", "error", finishErr)
		if revokeErr := h.staffAuth.Logout(r.Context(), result.SessionToken); revokeErr != nil {
			h.logger.Error("не удалось отозвать сессию после ошибки лимитера MFA", "error", revokeErr)
		}
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
		return
	}
	if recorder, ok := h.loginLimiter.(staffLoginSuccessRecorder); ok {
		if err := recorder.RecordSuccessfulLogin(r.Context(), loginClientIP(r), result.Email); err != nil {
			h.logger.Error("не удалось сбросить лимиты после успешной MFA", "error", err)
			if revokeErr := h.staffAuth.Logout(r.Context(), result.SessionToken); revokeErr != nil {
				h.logger.Error("не удалось отозвать сессию после ошибки лимитера MFA", "error", revokeErr)
			}
			writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
			return
		}
	}
	setStaffAuthCookies(w, result.SessionToken, result.CSRFToken, result.ExpiresAt, h.cookieSecure)
	writeJSON(w, http.StatusOK, staffMFAVerifyResponse{
		Staff: staffIdentityResponse{
			ID: result.StaffID, DisplayName: result.DisplayName, Email: result.Email,
			Roles: result.Roles, MustChangePassword: result.MustChangePassword,
		},
		RecoveryCodes: result.RecoveryCodes,
	})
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
		Slug: input.Slug, Title: input.Title, Description: input.Description,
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

func (h handlers) staffLogout(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	if !sameOrigin(r) {
		writeJSON(w, http.StatusForbidden, apiErrorResponse{Error: "origin_not_allowed"})
		return
	}

	sessionCookie, err := r.Cookie(staffSessionCookieName)
	if err != nil || sessionCookie.Value == "" {
		clearStaffAuthCookies(w, h.cookieSecure)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	identity, err := h.staffAuth.AuthenticateSession(r.Context(), sessionCookie.Value)
	if errors.Is(err, service.ErrInvalidStaffSession) {
		clearStaffAuthCookies(w, h.cookieSecure)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err != nil {
		h.logger.Error("ошибка проверки сессии при выходе сотрудника", "error", err)
		writeJSON(w, http.StatusInternalServerError, apiErrorResponse{Error: "internal_error"})
		return
	}
	if !csrfMatches(r, identity) {
		writeJSON(w, http.StatusForbidden, apiErrorResponse{Error: "csrf_token_invalid"})
		return
	}

	if err := h.staffAuth.Logout(r.Context(), sessionCookie.Value); err != nil {
		h.logger.Error("ошибка выхода сотрудника", "error", err)
		writeJSON(w, http.StatusInternalServerError, apiErrorResponse{Error: "internal_error"})
		return
	}
	clearStaffAuthCookies(w, h.cookieSecure)
	w.WriteHeader(http.StatusNoContent)
}

func decodeJSONBody(w http.ResponseWriter, r *http.Request, destination any) error {
	return decodeJSONBodyWithLimit(w, r, destination, maxStaffLoginBodyBytes)
}

func decodeJSONBodyWithLimit(w http.ResponseWriter, r *http.Request, destination any, maxBytes int64) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("multiple JSON values in request body")
		}
		return err
	}
	return nil
}

func sameOrigin(r *http.Request) bool {
	origins := r.Header.Values("Origin")
	if len(origins) != 1 {
		return false
	}
	origin := origins[0]
	if origin == "" || strings.TrimSpace(origin) != origin || strings.ContainsAny(origin, "?#") {
		return false
	}

	parsed, err := url.Parse(origin)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" ||
		parsed.User != nil || parsed.Path != "" || parsed.RawQuery != "" ||
		parsed.ForceQuery || parsed.Fragment != "" || parsed.Opaque != "" {
		return false
	}
	originScheme := strings.ToLower(parsed.Scheme)
	if originScheme != "http" && originScheme != "https" {
		return false
	}
	requestScheme, ok := effectiveRequestScheme(r)
	if !ok || originScheme != requestScheme {
		return false
	}

	originHost, originPort, ok := normalizedOriginAuthority(parsed.Host, originScheme)
	if !ok {
		return false
	}
	requestHost, requestPort, ok := normalizedOriginAuthority(r.Host, requestScheme)
	return ok && strings.EqualFold(originHost, requestHost) && originPort == requestPort
}

// effectiveRequestScheme uses the TLS connection when available. Behind the
// internal Nginx proxy, X-Forwarded-Proto is accepted only after Nginx has
// validated that the immediate peer belongs to TRUSTED_UPSTREAM_PROXY_CIDR.
// The explicit "untrusted" sentinel fails closed for other upstream peers.
func effectiveRequestScheme(r *http.Request) (string, bool) {
	if r.TLS != nil {
		return "https", true
	}

	values := r.Header.Values("X-Forwarded-Proto")
	if len(values) == 0 {
		// Direct HTTP is supported for local development and unit tests. The
		// production Nginx template always supplies a validated value/sentinel.
		return "http", true
	}
	if len(values) != 1 {
		return "", false
	}
	switch strings.ToLower(strings.TrimSpace(values[0])) {
	case "http":
		return "http", true
	case "https":
		return "https", true
	default:
		return "", false
	}
}

// normalizedOriginAuthority validates an origin authority and normalizes its
// effective port, so an omitted default port matches an explicit :80 or :443.
func normalizedOriginAuthority(authority, scheme string) (string, int, bool) {
	if authority == "" || strings.ContainsAny(authority, " \t\r\n") {
		return "", 0, false
	}
	parsed, err := url.Parse("//" + authority)
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.Path != "" ||
		parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" || parsed.Opaque != "" {
		return "", 0, false
	}
	if strings.HasSuffix(authority, ":") {
		return "", 0, false
	}

	hostname := strings.ToLower(parsed.Hostname())
	if hostname == "" || strings.ContainsAny(hostname, "%/\\,") {
		return "", 0, false
	}

	port := 0
	rawPort := parsed.Port()
	if rawPort == "" {
		switch scheme {
		case "http":
			port = 80
		case "https":
			port = 443
		default:
			return "", 0, false
		}
	} else {
		for _, digit := range rawPort {
			if digit < '0' || digit > '9' {
				return "", 0, false
			}
		}
		parsedPort, parseErr := strconv.Atoi(rawPort)
		if parseErr != nil || parsedPort < 1 || parsedPort > 65535 {
			return "", 0, false
		}
		port = parsedPort
	}
	return hostname, port, true
}

func sameOriginOrNoOrigin(r *http.Request) bool {
	return len(r.Header.Values("Origin")) == 0 || sameOrigin(r)
}

func csrfMatches(r *http.Request, identity domain.StaffSessionIdentity) bool {
	headerToken := r.Header.Get("X-CSRF-Token")
	if headerToken == "" || len(headerToken) > 128 {
		return false
	}
	digest := auth.HashToken(headerToken)
	if subtle.ConstantTimeCompare(digest[:], identity.CSRFTokenHash[:]) != 1 {
		return false
	}
	// Browsers can send both the legacy API-scoped cookie and the new root-scoped
	// cookie during migration. Accept only the cookie that matches this session
	// and the request header, regardless of duplicate-cookie ordering.
	for _, cookie := range r.Cookies() {
		if cookie.Name == staffCSRFCookieName && len(cookie.Value) <= 128 &&
			subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(headerToken)) == 1 {
			return true
		}
	}
	return false
}

func isUnsafeMethod(method string) bool {
	return method != http.MethodGet && method != http.MethodHead && method != http.MethodOptions
}

func staffHasRole(identity domain.StaffSessionIdentity, roleCode string) bool {
	for _, role := range identity.Roles {
		if role == roleCode {
			return true
		}
	}
	return false
}

// staffAdminMiddleware applies permissions for the whole /staff/admin/ namespace
// after normal session and CSRF validation. New routes therefore inherit
// default-deny for unassigned staff and administrator-only access for mutations.
func (h handlers) staffAdminMiddleware(next http.Handler) http.Handler {
	roleChecked := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		identity, ok := r.Context().Value(staffSessionContextKey{}).(domain.StaffSessionIdentity)
		if !ok || identity.StaffID <= 0 {
			writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
			return
		}

		allowed := staffHasRole(identity, "administrator")
		if !isUnsafeMethod(r.Method) {
			allowed = allowed || staffHasRole(identity, "curator")
		}
		if !allowed {
			writeJSON(w, http.StatusForbidden, apiErrorResponse{Error: "insufficient_permissions"})
			return
		}
		next.ServeHTTP(w, r)
	})
	return h.staffSessionMiddleware(roleChecked)
}

func (h handlers) staffSessionMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auditWriter := &staffAuditResponseWriter{ResponseWriter: w}
		w = auditWriter
		var auditIdentity *domain.StaffSessionIdentity
		defer func() {
			if shouldAuditStaffRequest(r) {
				h.recordStaffAudit(r, auditIdentity, staffAuditActionFromRequest(r), auditWriter.statusCode())
			}
		}()

		setNoStoreHeaders(w)
		sessionCookie, err := r.Cookie(staffSessionCookieName)
		if err != nil || sessionCookie.Value == "" {
			writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
			return
		}

		identity, err := h.staffAuth.AuthenticateSession(r.Context(), sessionCookie.Value)
		if errors.Is(err, service.ErrInvalidStaffSession) {
			writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
			return
		}
		if err != nil {
			h.logger.Error("ошибка проверки сессии сотрудника", "error", err)
			writeJSON(w, http.StatusInternalServerError, apiErrorResponse{Error: "internal_error"})
			return
		}
		if identity.StaffID <= 0 || identity.Email == "" || identity.ExpiresAt.IsZero() || !identity.ExpiresAt.After(time.Now()) {
			writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
			return
		}
		auditIdentity = &identity
		if !identity.MFAAuthenticated {
			writeJSON(w, http.StatusForbidden, apiErrorResponse{Error: "mfa_session_required"})
			return
		}

		if isUnsafeMethod(r.Method) {
			if !sameOrigin(r) {
				writeJSON(w, http.StatusForbidden, apiErrorResponse{Error: "origin_not_allowed"})
				return
			}
			if !csrfMatches(r, identity) {
				writeJSON(w, http.StatusForbidden, apiErrorResponse{Error: "csrf_token_invalid"})
				return
			}
		}
		if identity.MustChangePassword &&
			r.URL.Path != "/api/v1/staff/auth/me" &&
			r.URL.Path != "/api/v1/staff/auth/password" {
			writeJSON(w, http.StatusForbidden, apiErrorResponse{Error: "password_change_required"})
			return
		}
		if toucher, ok := h.staffAuth.(interface {
			TouchSession(context.Context, string, domain.StaffSessionIdentity) error
		}); ok {
			if err := toucher.TouchSession(r.Context(), sessionCookie.Value, identity); err != nil {
				if errors.Is(err, service.ErrInvalidStaffSession) {
					writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
					return
				}
				h.logger.Error("ошибка обновления активности сессии сотрудника", "error", err)
				writeJSON(w, http.StatusInternalServerError, apiErrorResponse{Error: "internal_error"})
				return
			}
		}
		ctx := context.WithValue(r.Context(), staffSessionContextKey{}, identity)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
func (h handlers) staffListSessions(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	identity, ok := r.Context().Value(staffSessionContextKey{}).(domain.StaffSessionIdentity)
	if !ok || identity.StaffID <= 0 {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	cookie, err := r.Cookie(staffSessionCookieName)
	if err != nil || cookie.Value == "" {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	api, ok := h.staffAuth.(staffSessionManagementAPI)
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
		return
	}
	sessions, err := api.ListSessions(r.Context(), identity, cookie.Value)
	if err != nil {
		h.writeAPIError(w, err, "получить активные сессии сотрудника")
		return
	}
	if sessions == nil {
		sessions = []domain.StaffSessionInfo{}
	}
	for i := range sessions {
		if strings.TrimSpace(sessions[i].UserAgent) == "" {
			sessions[i].UserAgent = "Неизвестное устройство"
		}
	}
	writeJSON(w, http.StatusOK, staffSessionsResponse{Sessions: sessions})
}

func (h handlers) staffRevokeSession(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	identity, ok := r.Context().Value(staffSessionContextKey{}).(domain.StaffSessionIdentity)
	if !ok || identity.StaffID <= 0 {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	sessionID, ok := parsePositiveID(w, r.PathValue("sessionID"))
	if !ok {
		return
	}
	cookie, err := r.Cookie(staffSessionCookieName)
	if err != nil || cookie.Value == "" {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	api, ok := h.staffAuth.(staffSessionManagementAPI)
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
		return
	}
	wasCurrent, err := api.RevokeSession(r.Context(), identity.StaffID, sessionID, cookie.Value)
	if err != nil {
		h.writeAPIError(w, err, "отозвать сессию сотрудника")
		return
	}
	if wasCurrent {
		clearStaffAuthCookies(w, h.cookieSecure)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h handlers) staffRevokeOtherSessions(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	identity, ok := r.Context().Value(staffSessionContextKey{}).(domain.StaffSessionIdentity)
	if !ok || identity.StaffID <= 0 {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	cookie, err := r.Cookie(staffSessionCookieName)
	if err != nil || cookie.Value == "" {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	api, ok := h.staffAuth.(staffSessionManagementAPI)
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
		return
	}
	count, err := api.RevokeOtherSessions(r.Context(), identity.StaffID, cookie.Value)
	if err != nil {
		h.writeAPIError(w, err, "завершить остальные сессии сотрудника")
		return
	}
	writeJSON(w, http.StatusOK, staffRevokeOthersResponse{RevokedCount: count})
}

func normalizeStaffUserAgent(value string) string {
	value = strings.ToValidUTF8(strings.TrimSpace(value), "")
	runes := []rune(value)
	if len(runes) > 512 {
		runes = runes[:512]
	}
	return string(runes)
}

// Only the direct TCP peer is trusted. Forwarded headers require explicit
// trusted-proxy configuration and are deliberately ignored here.
func staffRemoteIP(remoteAddr string) string {
	host, _, err := net.SplitHostPort(strings.TrimSpace(remoteAddr))
	if err != nil {
		host = strings.Trim(strings.TrimSpace(remoteAddr), "[]")
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return ""
	}
	return ip.String()
}

func (h handlers) staffMe(w http.ResponseWriter, r *http.Request) {
	identity, ok := r.Context().Value(staffSessionContextKey{}).(domain.StaffSessionIdentity)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	refreshStaffCSRFCookieForSPA(w, r, identity, h.cookieSecure)
	writeJSON(w, http.StatusOK, staffMeResponse{
		Staff: staffIdentityResponse{
			ID: identity.StaffID, DisplayName: identity.DisplayName, Email: identity.Email,
			Roles: identity.Roles, MustChangePassword: identity.MustChangePassword,
		},
		ExpiresAt: identity.ExpiresAt,
	})
}

func setNoStoreHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
}

func setStaffAuthCookies(w http.ResponseWriter, sessionToken, csrfToken string, expiresAt time.Time, secure bool) {
	maxAge := int(time.Until(expiresAt).Seconds())
	w.Header().Add("Set-Cookie", (&http.Cookie{
		Name: staffSessionCookieName, Value: sessionToken, Path: staffAuthCookiePath,
		Expires: expiresAt, MaxAge: maxAge, HttpOnly: true,
		Secure: secure, SameSite: http.SameSiteStrictMode,
	}).String())
	clearLegacyStaffCSRFCookie(w, secure)
	w.Header().Add("Set-Cookie", (&http.Cookie{
		Name: staffCSRFCookieName, Value: csrfToken, Path: staffCSRFCookiePath,
		Expires: expiresAt, MaxAge: maxAge, HttpOnly: false,
		Secure: secure, SameSite: http.SameSiteStrictMode,
	}).String())
}

func clearStaffAuthCookies(w http.ResponseWriter, secure bool) {
	expired := time.Unix(1, 0).UTC()
	w.Header().Add("Set-Cookie", (&http.Cookie{
		Name: staffSessionCookieName, Value: "", Path: staffAuthCookiePath,
		Expires: expired, MaxAge: -1, HttpOnly: true,
		Secure: secure, SameSite: http.SameSiteStrictMode,
	}).String())
	w.Header().Add("Set-Cookie", (&http.Cookie{
		Name: staffCSRFCookieName, Value: "", Path: staffCSRFCookiePath,
		Expires: expired, MaxAge: -1, HttpOnly: false,
		Secure: secure, SameSite: http.SameSiteStrictMode,
	}).String())
	clearLegacyStaffCSRFCookie(w, secure)
}

// clearLegacyStaffCSRFCookie removes the CSRF cookie issued before it was moved
// to the SPA root path. The path must match the old cookie's Path attribute.
func clearLegacyStaffCSRFCookie(w http.ResponseWriter, secure bool) {
	w.Header().Add("Set-Cookie", (&http.Cookie{
		Name: staffCSRFCookieName, Value: "", Path: staffAuthCookiePath,
		Expires: time.Unix(1, 0).UTC(), MaxAge: -1, HttpOnly: false,
		Secure: secure, SameSite: http.SameSiteStrictMode,
	}).String())
}

// refreshStaffCSRFCookieForSPA migrates existing sessions without requiring users
// to log in again. Only a token whose digest matches the authenticated session
// may be reissued at the root path where the SPA can read it.
func refreshStaffCSRFCookieForSPA(
	w http.ResponseWriter,
	r *http.Request,
	identity domain.StaffSessionIdentity,
	secure bool,
) {
	var token string
	for _, cookie := range r.Cookies() {
		if cookie.Name != staffCSRFCookieName || cookie.Value == "" || len(cookie.Value) > 128 {
			continue
		}
		digest := auth.HashToken(cookie.Value)
		if subtle.ConstantTimeCompare(digest[:], identity.CSRFTokenHash[:]) == 1 {
			token = cookie.Value
			break
		}
	}
	if token == "" {
		return
	}

	maxAge := int(time.Until(identity.ExpiresAt).Seconds())
	if maxAge < 1 {
		return
	}
	clearLegacyStaffCSRFCookie(w, secure)
	w.Header().Add("Set-Cookie", (&http.Cookie{
		Name: staffCSRFCookieName, Value: token, Path: staffCSRFCookiePath,
		Expires: identity.ExpiresAt, MaxAge: maxAge, HttpOnly: false,
		Secure: secure, SameSite: http.SameSiteStrictMode,
	}).String())
}

func (h handlers) live(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, healthResponse{Status: "ok"})
}

func (h handlers) ready(w http.ResponseWriter, r *http.Request) {
	if h.database == nil {
		h.logger.Error("проверка готовности невозможна: пул PostgreSQL не настроен")
		writeJSON(w, http.StatusServiceUnavailable, healthResponse{Status: "unavailable"})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), readinessTimeout)
	defer cancel()
	if err := h.database.Ping(ctx); err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			h.logger.Warn("проверка готовности PostgreSQL прервана", "error", err)
		} else {
			h.logger.Error("проверка готовности PostgreSQL завершилась ошибкой", "error", err)
		}
		writeJSON(w, http.StatusServiceUnavailable, healthResponse{Status: "unavailable"})
		return
	}
	if h.loginLimiter != nil {
		if err := h.loginLimiter.Ping(ctx); err != nil {
			h.logger.Error("проверка готовности Redis-лимитера входа завершилась ошибкой", "error", err)
			writeJSON(w, http.StatusServiceUnavailable, healthResponse{Status: "unavailable"})
			return
		}
	}
	if h.staffActionLimiter != nil {
		if err := h.staffActionLimiter.Ping(ctx); err != nil {
			h.logger.Error("проверка готовности Redis-лимитера действий сотрудников завершилась ошибкой", "error", err)
			writeJSON(w, http.StatusServiceUnavailable, healthResponse{Status: "unavailable"})
			return
		}
	}
	writeJSON(w, http.StatusOK, healthResponse{Status: "ok"})
}

type apiErrorResponse struct {
	Error string `json:"error"`
}

type coursesResponse struct {
	Courses []courseResponse `json:"courses"`
}

type courseResponse struct {
	ID          int64      `json:"id"`
	Slug        string     `json:"slug"`
	Title       string     `json:"title"`
	Description *string    `json:"description,omitempty"`
	PublishedAt *time.Time `json:"published_at,omitempty"`
	LessonCount int        `json:"lesson_count"`
}

type lessonsResponse struct {
	Lessons []lessonResponse `json:"lessons"`
}

type lessonResponse struct {
	ID              int64              `json:"id"`
	CourseID        int64              `json:"course_id"`
	CourseTitle     string             `json:"course_title"`
	Position        int                `json:"position"`
	LessonVersionID int64              `json:"lesson_version_id"`
	VersionNumber   int                `json:"version_number"`
	Title           string             `json:"title"`
	Description     *string            `json:"description,omitempty"`
	PublishedAt     *time.Time         `json:"published_at,omitempty"`
	QuestionCount   int                `json:"question_count"`
	Questions       []questionResponse `json:"questions"`
}

type questionResponse struct {
	ID             int64                  `json:"id"`
	QuestionNumber int                    `json:"question_number"`
	Prompt         string                 `json:"prompt"`
	AnswerType     string                 `json:"answer_type"`
	Options        []optionResponse       `json:"options"`
	BiblePassages  []biblePassageResponse `json:"bible_passages"`
}

type optionResponse struct {
	ID   int64  `json:"id"`
	Key  string `json:"key"`
	Text string `json:"text"`
}

type biblePassageResponse struct {
	ID              int64   `json:"id"`
	BookName        string  `json:"book_name"`
	Chapter         int     `json:"chapter"`
	StartVerse      int     `json:"start_verse"`
	EndVerse        int     `json:"end_verse"`
	TranslationName *string `json:"translation_name,omitempty"`
	PassageText     *string `json:"passage_text,omitempty"`
}

func (h handlers) listCourses(w http.ResponseWriter, r *http.Request) {
	courses, err := h.catalog.ListCourses(r.Context())
	if err != nil {
		h.writeAPIError(w, err, "получить каталог курсов")
		return
	}
	response := coursesResponse{Courses: make([]courseResponse, 0, len(courses))}
	for _, course := range courses {
		response.Courses = append(response.Courses, toCourseResponse(course))
	}
	writeJSON(w, http.StatusOK, response)
}

func (h handlers) getCourse(w http.ResponseWriter, r *http.Request) {
	courseID, ok := parsePositiveID(w, r.PathValue("courseID"))
	if !ok {
		return
	}
	course, err := h.catalog.GetCourse(r.Context(), courseID)
	if err != nil {
		h.writeAPIError(w, err, "получить курс")
		return
	}
	writeJSON(w, http.StatusOK, toCourseResponse(course))
}

func (h handlers) listCourseLessons(w http.ResponseWriter, r *http.Request) {
	courseID, ok := parsePositiveID(w, r.PathValue("courseID"))
	if !ok {
		return
	}
	lessons, err := h.catalog.ListCourseLessons(r.Context(), courseID)
	if err != nil {
		h.writeAPIError(w, err, "получить уроки курса")
		return
	}
	response := lessonsResponse{Lessons: make([]lessonResponse, 0, len(lessons))}
	for _, lesson := range lessons {
		response.Lessons = append(response.Lessons, toLessonResponse(lesson))
	}
	writeJSON(w, http.StatusOK, response)
}

func (h handlers) getLesson(w http.ResponseWriter, r *http.Request) {
	lessonID, ok := parsePositiveID(w, r.PathValue("lessonID"))
	if !ok {
		return
	}
	detail, err := h.catalog.GetLessonDetail(r.Context(), lessonID)
	if err != nil {
		h.writeAPIError(w, err, "получить урок")
		return
	}
	response := toLessonResponse(detail.Lesson)
	response.Questions = make([]questionResponse, 0, len(detail.Questions))
	for _, question := range detail.Questions {
		response.Questions = append(response.Questions, toQuestionResponse(question))
	}
	writeJSON(w, http.StatusOK, response)
}

func (h handlers) getLessonInCourse(w http.ResponseWriter, r *http.Request) {
	courseID, ok := parsePositiveID(w, r.PathValue("courseID"))
	if !ok {
		return
	}
	lessonID, ok := parsePositiveID(w, r.PathValue("lessonID"))
	if !ok {
		return
	}
	detail, err := h.catalog.GetLessonDetailInCourse(r.Context(), courseID, lessonID)
	if err != nil {
		h.writeAPIError(w, err, "получить урок в рамках курса")
		return
	}
	response := toLessonResponse(detail.Lesson)
	response.Questions = make([]questionResponse, 0, len(detail.Questions))
	for _, question := range detail.Questions {
		response.Questions = append(response.Questions, toQuestionResponse(question))
	}
	writeJSON(w, http.StatusOK, response)
}

func toCourseResponse(course domain.Course) courseResponse {
	return courseResponse{
		ID: course.ID, Slug: course.Slug, Title: course.Title,
		Description: course.Description, PublishedAt: course.PublishedAt,
		LessonCount: course.LessonCount,
	}
}

func toLessonResponse(lesson domain.Lesson) lessonResponse {
	return lessonResponse{
		ID: lesson.ID, CourseID: lesson.CourseID, CourseTitle: lesson.CourseTitle,
		Position: lesson.Position, LessonVersionID: lesson.LessonVersionID,
		VersionNumber: lesson.VersionNumber, Title: lesson.Title,
		Description: lesson.Description, PublishedAt: lesson.PublishedAt,
		QuestionCount: lesson.QuestionCount, Questions: make([]questionResponse, 0),
	}
}

func toQuestionResponse(question domain.LessonQuestion) questionResponse {
	response := questionResponse{
		ID: question.ID, QuestionNumber: question.QuestionNumber,
		Prompt: question.Prompt, AnswerType: question.AnswerType,
		Options:       make([]optionResponse, 0, len(question.Options)),
		BiblePassages: make([]biblePassageResponse, 0, len(question.BiblePassages)),
	}
	for _, option := range question.Options {
		response.Options = append(response.Options, optionResponse{
			ID: option.ID, Key: option.Key, Text: option.Text,
		})
	}
	for _, passage := range question.BiblePassages {
		response.BiblePassages = append(response.BiblePassages, biblePassageResponse{
			ID: passage.ID, BookName: passage.BookName, Chapter: passage.Chapter,
			StartVerse: passage.StartVerse, EndVerse: passage.EndVerse,
			TranslationName: passage.TranslationName, PassageText: passage.PassageText,
		})
	}
	return response
}

func parsePositiveID(w http.ResponseWriter, raw string) (int64, bool) {
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_id"})
		return 0, false
	}
	return id, true
}

func (h handlers) writeAPIError(w http.ResponseWriter, err error, operation string) {
	switch {
	case errors.Is(err, domain.ErrInvalidInput):
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_input"})
	case errors.Is(err, domain.ErrNotFound):
		writeJSON(w, http.StatusNotFound, apiErrorResponse{Error: "not_found"})
	case errors.Is(err, domain.ErrConflict):
		writeJSON(w, http.StatusConflict, apiErrorResponse{Error: "conflict"})
	case errors.Is(err, domain.ErrActiveCourse):
		writeJSON(w, http.StatusConflict, apiErrorResponse{Error: "active_course_exists"})
	case errors.Is(err, domain.ErrNoCurator):
		writeJSON(w, http.StatusConflict, apiErrorResponse{Error: "curator_not_assigned"})
	case errors.Is(err, domain.ErrLegacyProgress):
		writeJSON(w, http.StatusConflict, apiErrorResponse{Error: "legacy_progress_requires_review"})
	case errors.Is(err, domain.ErrRateLimited):
		w.Header().Set("Retry-After", "60")
		writeJSON(w, http.StatusTooManyRequests, apiErrorResponse{Error: "rate_limited"})
	case errors.Is(err, domain.ErrInvalidState):
		writeJSON(w, http.StatusConflict, apiErrorResponse{Error: "invalid_state"})
	case isDatabaseUnavailable(err):
		h.logger.Warn("PostgreSQL временно недоступен", "operation", operation, "error", err)
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
	default:
		h.logger.Error("ошибка API каталога", "operation", operation, "error", err)
		writeJSON(w, http.StatusInternalServerError, apiErrorResponse{Error: "internal_error"})
	}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
