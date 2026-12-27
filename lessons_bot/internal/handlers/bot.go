package telegrambot

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"sync"

	"github.com/Quantum103/Tele_arch/lessons_bot/internal/models"
)

type StudentRegistrar interface {
	EnsureByTelegramID(context.Context, models.EnsureStudentParams) (models.Student, error)
}

type CourseCatalog interface {
	ListCourses(context.Context) ([]models.Course, error)
	GetCourse(context.Context, int64) (models.Course, error)
	ListCourseLessons(context.Context, int64) ([]models.Lesson, error)
	GetLessonDetailInCourse(context.Context, int64, int64) (models.LessonDetail, error)
	GetLessonDetail(context.Context, int64) (models.LessonDetail, error)
}

type LearningNavigator interface {
	StartLesson(context.Context, int64, int64, string) (models.Progress, error)
	GetProgress(context.Context, int64, int64) (models.Progress, error)
	OpenQuestion(context.Context, int64, int64, int64) (models.NavigationState, error)
	PreviousQuestion(context.Context, int64, int64) (models.NavigationState, error)
	NextQuestion(context.Context, int64, int64) (models.NavigationState, error)
	CompleteLesson(context.Context, int64, int64) (models.Enrollment, error)
}

type StudentConversationAPI interface {
	CreateStudentMessage(context.Context, models.CreateStudentConversationMessageParams) (models.ConversationMessage, error)
	SetStudentChatMode(context.Context, int64, bool) error
	SetStudentLessonMode(context.Context, int64, bool) error
	IsStudentChatMode(context.Context, int64) (bool, error)
}

type StudentReferralAssigner interface {
	AssignStudentByReferral(context.Context, int64, string) (models.ReferralAssignmentResult, error)
}

type StudentLessonReferralAssigner interface {
	AssignStudentByLessonReferral(context.Context, int64, string) (models.LessonReferralAssignmentResult, error)
}

type Bot struct {
	api                TelegramAPI
	students           StudentRegistrar
	catalog            CourseCatalog
	learning           LearningNavigator
	logger             *slog.Logger
	chapterPublisher   ChapterLinkReader
	conversations      StudentConversationAPI
	studentReferrals   StudentReferralAssigner
	webAppURL          string
	messageRateLimiter *telegramMessageRateLimiter

	updateWorkerCount   int
	updateQueueCapacity int
	updateDeduplicator  UpdateDeduplicator

	// Main-message IDs are UI cache only; learning state remains in Lessons Service.
	messageMu     sync.RWMutex
	mainMessages  map[int64]int64
	choiceMu      sync.Mutex
	choiceEditing map[answerStateKey]bool
	multiDrafts   map[answerStateKey]map[int64]struct{}

	callbackAckMu    sync.Mutex
	callbackAckSeen  map[string]struct{}
	callbackAckOrder []string
	callbackAckNext  int
}

func NewBot(api TelegramAPI, students StudentRegistrar, catalog CourseCatalog, learning LearningNavigator, logger *slog.Logger) *Bot {
	return NewBotWithChapterPublisherAndConversationsAndStudentReferrals(api, students, catalog, learning, logger, nil, nil, nil)
}

func NewBotWithChapterPublisher(api TelegramAPI, students StudentRegistrar, catalog CourseCatalog, learning LearningNavigator, logger *slog.Logger, publisher ChapterLinkReader) *Bot {
	return NewBotWithChapterPublisherAndConversationsAndStudentReferrals(api, students, catalog, learning, logger, publisher, nil, nil)
}

func NewBotWithChapterPublisherAndConversations(api TelegramAPI, students StudentRegistrar, catalog CourseCatalog, learning LearningNavigator, logger *slog.Logger, publisher ChapterLinkReader, conversations StudentConversationAPI) *Bot {
	return NewBotWithChapterPublisherAndConversationsAndStudentReferrals(api, students, catalog, learning, logger, publisher, conversations, nil)
}

func NewBotWithChapterPublisherAndConversationsAndStudentReferrals(
	api TelegramAPI,
	students StudentRegistrar,
	catalog CourseCatalog,
	learning LearningNavigator,
	logger *slog.Logger,
	publisher ChapterLinkReader,
	conversations StudentConversationAPI,
	studentReferrals StudentReferralAssigner,
) *Bot {
	if logger == nil {
		logger = slog.Default()
	}
	return &Bot{
		api: api, students: students, catalog: catalog, learning: learning, logger: logger,
		chapterPublisher: publisher, conversations: conversations, studentReferrals: studentReferrals,
		messageRateLimiter: newTelegramMessageRateLimiter(),
		updateWorkerCount: defaultUpdateWorkerCount, updateQueueCapacity: defaultUpdateQueueCapacity,
		mainMessages: make(map[int64]int64), choiceEditing: make(map[answerStateKey]bool),
		multiDrafts: make(map[answerStateKey]map[int64]struct{}),
		callbackAckSeen: make(map[string]struct{}),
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

// ConfigureUpdateWorkerPool sets worker and per-worker queue limits before Run.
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
