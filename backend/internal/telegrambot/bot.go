package telegrambot

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"sync"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/service"
)

type StudentRegistrar interface {
	EnsureByTelegramID(context.Context, domain.EnsureStudentParams) (domain.Student, error)
}

// StudentAssignmentProvisioner is the explicit Mentorship dependency used
// after student registration. Identity owns account creation, not assignments.
type StudentAssignmentProvisioner interface {
	EnsureStudentAssigned(context.Context, int64) error
}

type CourseCatalog interface {
	ListCourses(context.Context) ([]domain.Course, error)
	GetCourse(context.Context, int64) (domain.Course, error)
	ListCourseLessons(context.Context, int64) ([]domain.Lesson, error)
	GetLessonDetailInCourse(context.Context, int64, int64) (domain.LessonDetail, error)
	GetLessonDetail(context.Context, int64) (domain.LessonDetail, error)
}

type LearningNavigator interface {
	StartLesson(context.Context, int64, int64, string) (domain.Progress, error)
	GetProgress(context.Context, int64, int64) (domain.Progress, error)
	OpenQuestion(context.Context, int64, int64, int64) (service.NavigationState, error)
	PreviousQuestion(context.Context, int64, int64) (service.NavigationState, error)
	NextQuestion(context.Context, int64, int64) (service.NavigationState, error)
	CompleteLesson(context.Context, int64, int64) (domain.Enrollment, error)
}

type StudentConversationAPI interface {
	CreateStudentMessage(context.Context, domain.CreateStudentConversationMessageParams) (domain.ConversationMessage, error)
	SetStudentChatMode(context.Context, int64, bool) error
	SetStudentLessonMode(context.Context, int64, bool) error
	IsStudentChatMode(context.Context, int64) (bool, error)
}

type StaffTelegramBotAPI interface {
	BindTelegramAccount(context.Context, int64, string, string) (domain.StaffTelegramAccount, error)
	FindByTelegramID(context.Context, int64) (domain.StaffTelegramAccount, error)
	RestoreNotifications(context.Context, int64) error
}

type StudentReferralAssigner interface {
	AssignStudentByReferral(context.Context, int64, string) (domain.ReferralAssignmentResult, error)
}

type StudentLessonReferralAssigner interface {
	AssignStudentByLessonReferral(context.Context, int64, string) (domain.LessonReferralAssignmentResult, error)
}

type Bot struct {
	api                TelegramAPI
	students           StudentRegistrar
	studentAssignments StudentAssignmentProvisioner
	catalog            CourseCatalog
	learning           LearningNavigator
	logger             *slog.Logger
	chapterPublisher   ChapterPagePublisher
	conversations      StudentConversationAPI
	staffTelegram      StaffTelegramBotAPI
	studentReferrals   StudentReferralAssigner
	webAppURL          string
	messageRateLimiter *telegramMessageRateLimiter

	updateWorkerCount   int
	updateQueueCapacity int
	updateDeduplicator  UpdateDeduplicator

	// ID основного сообщения — только кэш Telegram UI, не источник состояния обучения.
	messageMu     sync.RWMutex
	mainMessages  map[int64]int64
	choiceMu      sync.Mutex
	choiceEditing map[answerStateKey]bool
	multiDrafts   map[answerStateKey]map[int64]struct{}

	// Callback acknowledgements are UI-only and deduplicated independently of
	// business update retries. The fixed-size ring bounds memory usage.
	callbackAckMu    sync.Mutex
	callbackAckSeen  map[string]struct{}
	callbackAckOrder []string
	callbackAckNext  int
}

func NewBot(api TelegramAPI, students StudentRegistrar, catalog CourseCatalog, learning LearningNavigator, logger *slog.Logger) *Bot {
	return NewBotWithChapterPublisher(api, students, catalog, learning, logger, nil)
}

// NewBotWithChapterPublisher keeps the original constructor contract.
func NewBotWithChapterPublisher(api TelegramAPI, students StudentRegistrar, catalog CourseCatalog, learning LearningNavigator, logger *slog.Logger, publisher ChapterPagePublisher) *Bot {
	return NewBotWithChapterPublisherAndConversations(api, students, catalog, learning, logger, publisher, nil)
}

// NewBotWithChapterPublisherAndConversations reuses the current Telegram Bot API client.
func NewBotWithChapterPublisherAndConversations(api TelegramAPI, students StudentRegistrar, catalog CourseCatalog, learning LearningNavigator, logger *slog.Logger, publisher ChapterPagePublisher, conversations StudentConversationAPI) *Bot {
	return NewBotWithChapterPublisherAndConversationsAndStaffTelegram(api, students, catalog, learning, logger, publisher, conversations, nil)
}

// NewBotWithChapterPublisherAndConversationsAndStaffTelegram adds verified curator account binding.
func NewBotWithChapterPublisherAndConversationsAndStaffTelegram(api TelegramAPI, students StudentRegistrar, catalog CourseCatalog, learning LearningNavigator, logger *slog.Logger, publisher ChapterPagePublisher, conversations StudentConversationAPI, staffTelegram StaffTelegramBotAPI) *Bot {
	return NewBotWithChapterPublisherAndConversationsAndStaffTelegramAndStudentReferrals(
		api, students, catalog, learning, logger, publisher, conversations, staffTelegram, nil,
	)
}

// NewBotWithChapterPublisherAndConversationsAndStaffTelegramAndStudentReferrals adds /start referral support.
func NewBotWithChapterPublisherAndConversationsAndStaffTelegramAndStudentReferrals(
	api TelegramAPI,
	students StudentRegistrar,
	catalog CourseCatalog,
	learning LearningNavigator,
	logger *slog.Logger,
	publisher ChapterPagePublisher,
	conversations StudentConversationAPI,
	staffTelegram StaffTelegramBotAPI,
	studentReferrals StudentReferralAssigner,
) *Bot {
	if logger == nil {
		logger = slog.Default()
	}
	return &Bot{
		api: api, students: students, catalog: catalog, learning: learning, logger: logger,
		chapterPublisher: publisher, conversations: conversations, staffTelegram: staffTelegram,
		studentReferrals:   studentReferrals,
		messageRateLimiter: newTelegramMessageRateLimiter(),
		updateWorkerCount:  defaultUpdateWorkerCount, updateQueueCapacity: defaultUpdateQueueCapacity,
		mainMessages: make(map[int64]int64), choiceEditing: make(map[answerStateKey]bool),
		multiDrafts:      make(map[answerStateKey]map[int64]struct{}),
		callbackAckSeen:  make(map[string]struct{}),
		callbackAckOrder: make([]string, 0, callbackAckCacheCapacity),
	}
}

// SetWebAppURL configures the HTTPS URL opened by the Telegram Mini App button.
func (b *Bot) SetWebAppURL(rawURL string) error {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		b.webAppURL = ""
		return nil
	}
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil || parsed.Fragment != "" {
		return fmt.Errorf("TELEGRAM_WEBAPP_URL must be an absolute HTTPS URL without credentials or fragment")
	}
	b.webAppURL = parsed.String()
	return nil
}

// ConfigureUpdateWorkerPool sets worker and per-worker queue limits. Configure
// the pool before calling Run; the values are read once when Run starts.
func (b *Bot) ConfigureUpdateWorkerPool(workerCount, queueCapacity int) error {
	if workerCount < 1 || workerCount > 32 {
		return fmt.Errorf("Telegram update worker count must be between 1 and 32")
	}
	if queueCapacity < 1 || queueCapacity > 256 {
		return fmt.Errorf("Telegram update queue capacity must be between 1 and 256")
	}
	b.updateWorkerCount = workerCount
	b.updateQueueCapacity = queueCapacity
	return nil
}

// SetStudentAssignmentProvisioner wires the Mentorship capability separately
// from Identity so registration cannot silently own curator assignment.
func (b *Bot) SetStudentAssignmentProvisioner(provisioner StudentAssignmentProvisioner) {
	if b == nil {
		return
	}
	b.studentAssignments = provisioner
}
