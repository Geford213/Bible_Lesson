package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/bibletext"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/bootstrapadmin"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/config"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/database"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/httpserver"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/repository"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/service"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/telegrambot"
	"github.com/redis/go-redis/v9"
)

const appShutdownTimeout = 40 * time.Second

func main() {
	if len(os.Args) == 2 {
		switch os.Args[1] {
		case "healthcheck":
			if err := runHealthcheck(); err != nil {
				os.Exit(1)
			}
			return
		case "bootstrap-admin-password-once":
			if err := bootstrapadmin.ConsumeInitialPasswordFile(
				os.Getenv("BOOTSTRAP_ADMIN_PASSWORD_OUTPUT_FILE"), os.Stdout,
			); err != nil {
				fmt.Fprintf(os.Stderr, "не удалось получить первоначальный пароль администратора: %v\n", err)
				os.Exit(1)
			}
			return
		}
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	if err := run(logger); err != nil {
		logger.Error("приложение завершилось с ошибкой", "error", err)
		os.Exit(1)
	}
}

// logBootstrapResult deliberately records only non-secret bootstrap metadata.
func logBootstrapResult(logger *slog.Logger, result bootstrapadmin.Result) {
	if logger == nil {
		return
	}
	if !result.Created {
		logger.Info("первоначальная регистрация администратора пропущена: активный администратор уже существует")
		return
	}
	if result.PasswordFileReady {
		logger.Warn("создан первый администратор; начальный пароль сохранён вне логов. Получите его один раз командой docker compose run --rm --no-deps backend bootstrap-admin-password-once и сразу сохраните в менеджере паролей",
			"email", result.Email,
		)
		return
	}
	logger.Info("создан первый администратор с паролем из BOOTSTRAP_ADMIN_PASSWORD; пароль не выводится в логи",
		"email", result.Email,
	)
}

func runHealthcheck() error {
	client := &http.Client{Timeout: 2 * time.Second}
	return checkReadiness(client, "http://127.0.0.1:8080/health/ready")
}

func checkReadiness(client *http.Client, endpoint string) error {
	if client == nil {
		return errors.New("healthcheck HTTP client is nil")
	}
	response, err := client.Get(endpoint)
	if err != nil {
		return fmt.Errorf("request readiness endpoint: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("readiness endpoint returned %s", response.Status)
	}
	return nil
}

func run(logger *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	mfaEncryptionKey, err := readStaffMFAEncryptionKey()
	if err != nil {
		return err
	}
	staffReferralHMACKey, err := readStaffReferralHMACKey()
	if err != nil {
		return err
	}
	if bytes.Equal(mfaEncryptionKey, staffReferralHMACKey) {
		return fmt.Errorf("STAFF_REFERRAL_HMAC_KEY must be independent from STAFF_MFA_ENCRYPTION_KEY")
	}

	startupCtx, cancelStartup := context.WithTimeout(context.Background(), cfg.Database.ConnectTimeout)
	pools, err := database.OpenPools(startupCtx, cfg.Database)
	cancelStartup()
	if err != nil {
		return err
	}
	defer pools.Close()

	runtimePool := pools.Runtime
	systemPool := pools.System

	bootstrapCtx, cancelBootstrap := context.WithTimeout(context.Background(), cfg.Database.ConnectTimeout)
	bootstrapResult, err := bootstrapadmin.EnsureInitialAdministrator(
		bootstrapCtx,
		runtimePool,
		os.Getenv("BOOTSTRAP_ADMIN_EMAIL"),
		os.Getenv("BOOTSTRAP_ADMIN_PASSWORD"),
		os.Getenv("BOOTSTRAP_ADMIN_PASSWORD_OUTPUT_FILE"),
	)
	cancelBootstrap()
	if err != nil {
		return fmt.Errorf("инициализировать первого администратора: %w", err)
	}
	logBootstrapResult(logger, bootstrapResult)

	redisClient := redis.NewClient(&redis.Options{
		Addr: cfg.Redis.Addr, Password: cfg.Redis.Password, DB: cfg.Redis.DB,
		DialTimeout: cfg.Redis.ConnectTimeout, ReadTimeout: 2 * time.Second,
		WriteTimeout: 2 * time.Second, PoolSize: 16, MinIdleConns: 2,
		PoolTimeout: time.Second, MaxRetries: -1,
	})
	redisCtx, cancelRedis := context.WithTimeout(context.Background(), cfg.Redis.ConnectTimeout)
	if err := redisClient.Ping(redisCtx).Err(); err != nil {
		cancelRedis()
		_ = redisClient.Close()
		return fmt.Errorf("подключиться к Redis для лимитера входа: %w", err)
	}
	cancelRedis()
	defer redisClient.Close()
	loginLimiter := httpserver.NewRedisStaffLoginLimiter(redisClient)
	staffActionLimiter := httpserver.NewRedisStaffSensitiveActionLimiter(redisClient)
	miniAppRateLimiter := httpserver.NewRedisMiniAppRequestRateLimiter(redisClient)

	studentRepository := repository.NewStudentRepositoryWithPools(runtimePool, systemPool)
	studentService := service.NewStudentService(studentRepository)
	catalogRepository := repository.NewCatalogRepository(systemPool)
	contentRepository := repository.NewContentRepository(systemPool)
	catalogService := service.NewCatalogService(catalogRepository, contentRepository)
	authoringService := service.NewAuthoringService(catalogRepository)
	courseEnrollmentRepository := repository.NewCourseEnrollmentRepositoryWithPools(runtimePool, systemPool)
	curatorLearningService := service.NewCuratorLearningService(repository.NewCuratorLearningRepository(systemPool))
	learningService := service.NewLearningService(
		studentService,
		catalogRepository,
		contentRepository,
		repository.NewEnrollmentRepositoryWithPools(runtimePool, systemPool),
		repository.NewAnswerRepositoryWithPools(runtimePool, systemPool),
		courseEnrollmentRepository,
	)
	conversationService := service.NewConversationServiceWithPolicy(
		repository.NewConversationRepositoryWithPools(runtimePool, systemPool),
		service.ResponseWaitPolicy{
			FirstReminderAfter:  cfg.CuratorReminderFirstAfter,
			SecondReminderAfter: cfg.CuratorReminderSecondAfter,
			EscalationAfter:     cfg.CuratorEscalationAfter,
		},
	)
	staffTelegramService := service.NewStaffTelegramService(repository.NewStaffTelegramRepository(systemPool))
	staffManagementRepository, err := repository.NewStaffManagementRepositoryWithReferralHMACKey(systemPool, staffReferralHMACKey)
	if err != nil {
		return fmt.Errorf("настроить HMAC реферальных ссылок: %w", err)
	}
	referralBackfillCtx, cancelReferralBackfill := context.WithTimeout(context.Background(), cfg.Database.ConnectTimeout)
	err = staffManagementRepository.BackfillLegacyReferralCodes(referralBackfillCtx)
	cancelReferralBackfill()
	if err != nil {
		return fmt.Errorf("перенести старые реферальные коды в HMAC: %w", err)
	}
	staffReferralService := service.NewStaffReferralService(staffManagementRepository, conversationService)

	var telegramAPI *telegrambot.HTTPClient
	var notificationAPI *telegrambot.HTTPClient
	var botUsernameProvider httpserver.TelegramBotUsernameProvider
	// E2E mode disables outbound Telegram polling/delivery only. The same configured
	// token is still passed to MiniAppDependencies and used to verify signed initData.
	e2eDisableTelegramWorkers := strings.EqualFold(strings.TrimSpace(os.Getenv("APP_ENV")), "test") &&
		strings.EqualFold(strings.TrimSpace(os.Getenv("E2E_DISABLE_TELEGRAM_BOT")), "true")
	if cfg.TelegramBotToken != "" && !e2eDisableTelegramWorkers {
		telegramAPI = telegrambot.NewHTTPClient(cfg.TelegramBotToken)
		botUsernameProvider = newCachedTelegramBotUsernameProvider(telegramAPI)
	}

	staffAuthService, err := service.NewStaffAuthServiceWithMFA(
		repository.NewStaffAuthRepository(systemPool), mfaEncryptionKey,
	)
	if err != nil {
		return fmt.Errorf("настроить обязательную MFA сотрудников: %w", err)
	}
	staffManagementService := service.NewStaffManagementServiceWithMFAReauth(
		staffManagementRepository, staffAuthService, conversationService,
	)

	server := &http.Server{
		Addr: cfg.HTTPAddr,
		Handler: httpserver.WithTrustedProxyCIDRs(
			httpserver.NewHandlerWithTelegramMiniApp(
				httpserver.NewHandlerWithStaffAuthAndAuthoringAndManagementAndLoginLimiterAndConversationsAndTelegramAndCourseLearningAndReferralLinks(
					systemPool, logger, catalogService,
					staffAuthService,
					authoringService,
					staffManagementService,
					conversationService, staffTelegramService, curatorLearningService,
					staffReferralService, botUsernameProvider, loginLimiter, true, staffActionLimiter,
				),
				httpserver.MiniAppDependencies{
					BotToken:      cfg.TelegramBotToken,
					Students:      studentService,
					Cabinet:       learningService,
					Catalog:       catalogService,
					Learning:      learningService,
					Conversations: conversationService,
					Sessions:      httpserver.NewRedisMiniAppSessionStore(redisClient),
					RateLimiter:   miniAppRateLimiter,
					CookieSecure:  true,
				},
			),
			cfg.TrustedProxyCIDRs,
		),
		ReadTimeout:       cfg.HTTPReadTimeout,
		ReadHeaderTimeout: cfg.HTTPReadHeaderTimeout,
		WriteTimeout:      cfg.HTTPWriteTimeout,
		IdleTimeout:       cfg.HTTPIdleTimeout,
	}

	signalCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	appCtx, cancelApp := context.WithCancel(signalCtx)
	defer cancelApp()

	componentErrors := make(chan error, 8)
	serverDone := make(chan struct{})
	go func() {
		defer close(serverDone)
		logger.Info("HTTP-сервер запускается", "address", cfg.HTTPAddr)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			componentErrors <- fmt.Errorf("HTTP-сервер: %w", err)
		}
	}()

	var botDone chan struct{}
	var notificationBotDone chan struct{}
	var deliveryDone chan struct{}
	var staffNotificationDone chan struct{}
	var chapterWorkerDone chan struct{}
	if cfg.TelegramBotToken == "" {
		logger.Info("Telegram-бот отключён: переменная TELEGRAM_BOT_TOKEN не задана")
	} else if e2eDisableTelegramWorkers {
		logger.Info("Telegram Bot API workers disabled by isolated E2E test configuration")
	} else {
		botDone = make(chan struct{})
		bibleChapterRepository := repository.NewBibleChapterRepository(systemPool)
		bibleChapterService := service.NewBibleChapterService(
			bibleChapterRepository,
			bibletext.NewMidvashClient(nil),
			bibletext.NewGetBibleClient(nil),
			logger,
		)
		chapterPublisher := telegrambot.NewTelegraphPublisherWithDependencies(
			os.Getenv("TELEGRAPH_ACCESS_TOKEN"),
			bibleChapterService,
			bibleChapterRepository,
		)
		if chapterPublisher == nil {
			logger.Warn("ссылки на полные главы отключены: переменная TELEGRAPH_ACCESS_TOKEN не задана")
		} else {
			chapterWorkerDone = make(chan struct{})
			chapterWorker := telegrambot.NewTelegraphPreparationWorker(
				bibleChapterRepository, chapterPublisher, logger, 2,
			)
			go func() {
				defer close(chapterWorkerDone)
				if err := chapterWorker.Run(appCtx); err != nil {
					componentErrors <- fmt.Errorf("Telegraph preparation worker: %w", err)
				}
			}()
		}
		bot := telegrambot.NewBotWithChapterPublisherAndConversationsAndStaffTelegramAndStudentReferrals(
			telegramAPI, studentService, catalogService, learningService,
			logger, chapterPublisher, conversationService, staffTelegramService, staffReferralService,
		)
		bot.SetUpdateDeduplicator(repository.NewTelegramUpdateDeduplicator(systemPool))
		if err := bot.SetWebAppURL(os.Getenv("TELEGRAM_WEBAPP_URL")); err != nil {
			return err
		}
		if err := bot.ConfigureUpdateWorkerPool(cfg.TelegramUpdateWorkers, cfg.TelegramUpdateQueueCapacity); err != nil {
			close(botDone)
			componentErrors <- fmt.Errorf("конфигурация пула Telegram updates: %w", err)
		} else {
			go func() {
				defer close(botDone)
				if err := bot.Run(appCtx); err != nil {
					componentErrors <- fmt.Errorf("Telegram-бот: %w", err)
				}
			}()
		}
		logger.Info("Telegram-бот и приём обновлений запущены")
	}

	if cfg.NotificationTelegramBotToken == "" {
		logger.Info("Telegram-бот уведомлений отключён: переменная NOTIFICATION_TELEGRAM_BOT_TOKEN не задана")
	} else if e2eDisableTelegramWorkers {
		logger.Info("Notification Telegram bot disabled by isolated E2E test configuration")
	} else {
		notificationBotDone = make(chan struct{})
		notificationAPI = telegrambot.NewHTTPClient(cfg.NotificationTelegramBotToken)
		notificationBot := telegrambot.NewNotificationBot(notificationAPI, staffTelegramService, logger)
		notificationBot.SetUpdateDeduplicator(repository.NewTelegramUpdateDeduplicatorForBot(systemPool, "notifications"))
		go func() {
			defer close(notificationBotDone)
			if err := notificationBot.Run(appCtx); err != nil {
				componentErrors <- fmt.Errorf("Telegram-бот уведомлений: %w", err)
			}
		}()
		logger.Info("Telegram-бот уведомлений и обработчик привязки запущены")
	}

	if telegramAPI != nil || notificationAPI != nil {
		deliveryDone = make(chan struct{})
		deliveryWorker := telegrambot.NewDeliveryWorker(
			repository.NewConversationDeliveryRepository(systemPool), telegramAPI, logger,
		)
		deliveryWorker.SetNotificationAPI(notificationAPI)
		deliveryWorker.SetPanelURL(os.Getenv("STAFF_PANEL_URL"))
		go func() {
			defer close(deliveryDone)
			if err := deliveryWorker.Run(appCtx); err != nil {
				componentErrors <- fmt.Errorf("Telegram delivery worker: %w", err)
			}
		}()
		logger.Info("Worker доставки Telegram запущен", "primary_bot_enabled", telegramAPI != nil, "notification_bot_enabled", notificationAPI != nil)
	}

	if notificationAPI != nil {
		staffNotificationDone = make(chan struct{})
		staffNotificationWorker := telegrambot.NewStaffNotificationWorker(
			repository.NewStaffEventNotificationRepository(systemPool), notificationAPI, logger,
		)
		go func() {
			defer close(staffNotificationDone)
			if err := staffNotificationWorker.Run(appCtx); err != nil {
				componentErrors <- fmt.Errorf("worker уведомлений сотрудников: %w", err)
			}
		}()
		logger.Info("Worker событийных уведомлений сотрудников запущен")
	}

	var componentErr error
	select {
	case componentErr = <-componentErrors:
		logger.Error("один из компонентов завершился с ошибкой", "error", componentErr)
	case <-signalCtx.Done():
		logger.Info("получен сигнал завершения")
	}

	cancelApp()
	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), appShutdownTimeout)
	defer cancelShutdown()

	shutdownErr := server.Shutdown(shutdownCtx)
	if shutdownErr != nil {
		_ = server.Close()
	}

	select {
	case <-serverDone:
	case <-shutdownCtx.Done():
		if shutdownErr == nil {
			shutdownErr = shutdownCtx.Err()
		}
	}
	if botDone != nil {
		select {
		case <-botDone:
		case <-shutdownCtx.Done():
			if shutdownErr == nil {
				shutdownErr = shutdownCtx.Err()
			}
		}
	}
	if notificationBotDone != nil {
		select {
		case <-notificationBotDone:
		case <-shutdownCtx.Done():
			if shutdownErr == nil {
				shutdownErr = shutdownCtx.Err()
			}
		}
	}
	if deliveryDone != nil {
		select {
		case <-deliveryDone:
		case <-shutdownCtx.Done():
			if shutdownErr == nil {
				shutdownErr = shutdownCtx.Err()
			}
		}
	}
	if staffNotificationDone != nil {
		select {
		case <-staffNotificationDone:
		case <-shutdownCtx.Done():
			if shutdownErr == nil {
				shutdownErr = shutdownCtx.Err()
			}
		}
	}
	if chapterWorkerDone != nil {
		select {
		case <-chapterWorkerDone:
		case <-shutdownCtx.Done():
			if shutdownErr == nil {
				shutdownErr = shutdownCtx.Err()
			}
		}
	}
	if shutdownErr != nil {
		return fmt.Errorf("остановка приложения: %w", shutdownErr)
	}
	logger.Info("HTTP-сервер и Telegram-бот остановлены")
	return componentErr
}

// cachedTelegramBotUsernameProvider resolves the bot username once and retries after failures.
type cachedTelegramBotUsernameProvider struct {
	api      *telegrambot.HTTPClient
	mu       sync.Mutex
	username string
}

func newCachedTelegramBotUsernameProvider(api *telegrambot.HTTPClient) *cachedTelegramBotUsernameProvider {
	return &cachedTelegramBotUsernameProvider{api: api}
}

func (p *cachedTelegramBotUsernameProvider) GetBotUsername(ctx context.Context) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.username != "" {
		return p.username, nil
	}
	if p.api == nil {
		return "", errors.New("Telegram Bot API is not configured")
	}

	lookupCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	me, err := p.api.GetMe(lookupCtx)
	if err != nil {
		return "", err
	}
	username := strings.TrimPrefix(strings.TrimSpace(me.Username), "@")
	if username == "" {
		return "", errors.New("Telegram Bot API returned an empty username")
	}
	p.username = username
	return username, nil
}

// readStaffMFAEncryptionKey loads the independent AES-256 key used to encrypt
// staff TOTP seeds. It is intentionally mandatory: production must fail closed.
func readStaffMFAEncryptionKey() ([]byte, error) {
	encoded := strings.TrimSpace(os.Getenv("STAFF_MFA_ENCRYPTION_KEY"))
	key, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil || len(key) != 32 {
		return nil, fmt.Errorf("STAFF_MFA_ENCRYPTION_KEY must be a base64-encoded 32-byte key (generate one with: openssl rand -base64 32)")
	}
	return key, nil
}

// readStaffReferralHMACKey loads the independent 256-bit key used to HMAC
// legacy Telegram referral codes. The key must remain stable across deployments.
func readStaffReferralHMACKey() ([]byte, error) {
	encoded := strings.TrimSpace(os.Getenv("STAFF_REFERRAL_HMAC_KEY"))
	key, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil || len(key) != 32 {
		return nil, fmt.Errorf("STAFF_REFERRAL_HMAC_KEY must be a base64-encoded 32-byte key (generate one with: openssl rand -base64 32)")
	}
	return key, nil
}
