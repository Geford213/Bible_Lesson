package httpserver

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/service"
)

const (
	readinessTimeout             = 2 * time.Second
	maxStaffLoginBodyBytes       = 8 << 10
	maxStaffAdminBodyBytes       = 16 << 10
	staffSessionCookieName       = "staff_session"
	staffCSRFCookieName          = "staff_csrf"
	staffTrustedDeviceCookieName = "staff_mfa_device"
	staffAuthCookiePath          = "/api/v1/staff/"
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

type staffTrustedDeviceAuthAPI interface {
	LoginWithTrustedDevice(context.Context, string, string, string, string, string) (service.StaffLoginResult, error)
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

// staffMFATokenSelfManagementAPI is the module-facing variant. Raw tokens are
// passed only in-memory so the Application layer can derive and validate digests.
type staffMFATokenSelfManagementAPI interface {
	GetStaffMFAStatus(context.Context, int64) (domain.StaffMFAStatus, error)
	StartStaffMFADeviceRotation(context.Context, int64, string, string, string) (service.StaffMFADeviceRotationStart, error)
	CompleteStaffMFADeviceRotation(context.Context, int64, int64, string, string) ([]string, error)
	CancelStaffMFADeviceRotation(context.Context, int64, int64, string) error
	RotateStaffMFARecoveryCodes(context.Context, int64, string, string, string) ([]string, error)
}

type staffSessionTouchWithIdentity interface {
	TouchSession(context.Context, string, domain.StaffSessionIdentity) error
}

type staffSessionCSRFTokenValidator interface {
	ValidateCSRFToken(context.Context, string, string) error
}

type StaffReferralAPI interface {
	GetReferralCode(context.Context, int64) (domain.StaffReferralCode, error)
	GetOrCreateReferralCode(context.Context, int64) (domain.StaffReferralCode, error)
	CreateLessonReferralLink(context.Context, int64, int64, int64) (domain.StaffLessonReferralLink, error)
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
		staffAdminMux.HandleFunc("GET /api/v1/staff/admin/dashboard/statistics", h.staffDashboardStatistics)
		staffAdminMux.HandleFunc("GET /api/v1/staff/admin/audit-events", h.staffListAuditEvents)
		if h.authoring != nil {
			staffAdminMux.Handle("POST /api/v1/staff/admin/import/docx/preview", h.staffSensitiveActionMiddleware(staffActionContentWrite, http.HandlerFunc(h.staffPreviewDOCX)))
			staffAdminMux.Handle("POST /api/v1/staff/admin/courses/{courseID}/import/docx", h.staffSensitiveActionMiddleware(staffActionContentWrite, http.HandlerFunc(h.staffImportDOCX)))
			staffAdminMux.Handle("POST /api/v1/staff/admin/staff/{staffID}/roles", h.staffSensitiveActionMiddleware(staffActionAccessControl, http.HandlerFunc(h.staffAssignRole)))
			staffAdminMux.Handle("DELETE /api/v1/staff/admin/staff/{staffID}/roles/{roleCode}", h.staffSensitiveActionMiddleware(staffActionAccessControl, http.HandlerFunc(h.staffRevokeRole)))
			staffAdminMux.HandleFunc("GET /api/v1/staff/admin/course-categories", h.staffListCourseCategories)
			staffAdminMux.Handle("POST /api/v1/staff/admin/course-categories", h.staffSensitiveActionMiddleware(staffActionContentWrite, http.HandlerFunc(h.staffCreateCourseCategory)))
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
		if h.authoring != nil {
			staffCourseBrowseMux := http.NewServeMux()
			staffCourseBrowseMux.HandleFunc("GET /api/v1/staff/courses", h.staffBrowseCourses)
			staffCourseBrowseMux.HandleFunc("GET /api/v1/staff/courses/{courseID}/lessons", h.staffBrowseCourseLessons)
			protectedCourseBrowse := h.staffCuratorOrAdminMiddleware(staffCourseBrowseMux)
			mux.Handle("/api/v1/staff/courses", protectedCourseBrowse)
			mux.Handle("/api/v1/staff/courses/", protectedCourseBrowse)
		}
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
			staffCourseLearningMux.Handle("POST /api/v1/staff/course-learning/students/{studentID}/courses/{courseEnrollmentID}/lessons/{lessonID}/approve",
				h.staffSensitiveActionMiddleware(staffActionContentReview, http.HandlerFunc(h.staffCuratorApproveLesson)))
			staffCourseLearningMux.Handle("POST /api/v1/staff/course-learning/attempts/{attemptID}/review", h.staffSensitiveActionMiddleware(staffActionContentReview, http.HandlerFunc(h.staffCuratorReviewAttempt)))
			mux.Handle("/api/v1/staff/course-learning/", h.staffCourseLearningMiddleware(staffCourseLearningMux))
		}
		if h.staffReferral != nil {
			staffReferralMux := http.NewServeMux()
			staffReferralMux.HandleFunc("GET /api/v1/staff/referral-link", h.staffReferralLink)
			staffReferralMux.Handle("POST /api/v1/staff/referral-link", h.staffSensitiveActionMiddleware(staffActionReferralLink, http.HandlerFunc(h.staffCreateReferralLink)))
			mux.Handle("/api/v1/staff/referral-link", h.staffCuratorMiddleware(staffReferralMux))
			mux.Handle("POST /api/v1/staff/referral-link/lesson",
				h.staffCuratorMiddleware(h.staffSensitiveActionMiddleware(staffActionReferralLink, http.HandlerFunc(h.staffCreateLessonReferralLink))))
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
