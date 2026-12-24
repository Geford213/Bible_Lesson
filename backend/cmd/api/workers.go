package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/config"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/database"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/scripture/adapters/getbible"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/scripture/adapters/midvash"
	scriptureoffline "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/scripture/adapters/offline"
	scripturepostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/scripture/adapters/postgres"
	scripturetelegraph "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/scripture/adapters/telegraph"
	scriptureapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/scripture/api"
	scriptureapp "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/scripture/application"
	scriptureports "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/scripture/ports"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/repository"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/telegrambot"
	"github.com/jackc/pgx/v5/pgxpool"
)

type applicationWorkers struct {
	botDone               chan struct{}
	notificationBotDone   chan struct{}
	deliveryDone          chan struct{}
	staffNotificationDone chan struct{}
	chapterWorkerDone     chan struct{}
	analyticsDone         chan struct{}
}

func startBackgroundWorkers(
	ctx context.Context,
	cfg config.Config,
	pools *database.Pools,
	services *applicationServices,
	telegram telegramRuntime,
	logger *slog.Logger,
	componentErrors chan<- error,
) (applicationWorkers, error) {
	var workers applicationWorkers

	if services != nil && services.analytics != nil {
		workers.analyticsDone = startAnalyticsWorker(ctx, services.analytics, logger)
	}

	if cfg.TelegramBotToken == "" {
		logger.Info("Telegram-бот отключён: переменная TELEGRAM_BOT_TOKEN не задана")
	} else if telegram.workersDisabled {
		logger.Info("Telegram Bot API workers disabled by isolated E2E test configuration")
	} else {
		var err error
		workers.botDone, workers.chapterWorkerDone, err = startPrimaryTelegramWorkers(
			ctx, cfg, pools.System, services, telegram.primaryAPI, logger, componentErrors,
		)
		if err != nil {
			return workers, err
		}
	}

	var notificationAPI *telegrambot.HTTPClient
	switch {
	case cfg.NotificationTelegramBotToken == "":
		logger.Info("Telegram-бот уведомлений отключён: переменная NOTIFICATION_TELEGRAM_BOT_TOKEN не задана")
	case telegram.workersDisabled:
		logger.Info("Notification Telegram bot disabled by isolated E2E test configuration")
	default:
		notificationAPI, workers.notificationBotDone = startNotificationTelegramBot(
			ctx, cfg.NotificationTelegramBotToken, pools.System, services, logger, componentErrors,
		)
	}

	if telegram.primaryAPI != nil || notificationAPI != nil {
		workers.deliveryDone = startDeliveryWorker(
			ctx, services, telegram.primaryAPI, notificationAPI, logger, componentErrors,
		)
	}

	if notificationAPI != nil {
		workers.staffNotificationDone = startStaffNotificationWorker(
			ctx, services, notificationAPI, logger, componentErrors,
		)
	}

	return workers, nil
}

func startPrimaryTelegramWorkers(
	ctx context.Context,
	cfg config.Config,
	systemPool *pgxpool.Pool,
	services *applicationServices,
	api *telegrambot.HTTPClient,
	logger *slog.Logger,
	componentErrors chan<- error,
) (chan struct{}, chan struct{}, error) {
	botDone := make(chan struct{})
	var chapterWorkerDone chan struct{}

	chapterStore := scripturepostgres.NewChapterStore(systemPool)
	primarySource, err := midvash.NewClient("", nil)
	if err != nil {
		return nil, nil, fmt.Errorf("configure Midvash Scripture source: %w", err)
	}
	secondarySource, err := getbible.NewClient("", nil)
	if err != nil {
		return nil, nil, fmt.Errorf("configure GetBible Scripture source: %w", err)
	}
	chapterService := scriptureapp.NewChapterService(
		chapterStore,
		primarySource,
		secondarySource,
		scriptureoffline.NewEmbeddedSource(),
		logger,
	)

	linkStore := scripturepostgres.NewTelegraphLinkStore(systemPool)
	var pageCreator scriptureports.TelegraphPageCreator
	accessToken := strings.TrimSpace(os.Getenv("TELEGRAPH_ACCESS_TOKEN"))
	if accessToken != "" {
		pageCreator, err = scripturetelegraph.NewClient(accessToken, nil)
		if err != nil {
			return nil, nil, fmt.Errorf("configure Telegraph API client: %w", err)
		}
	}

	chapterPublisherUseCase := scriptureapp.NewChapterPublisher(chapterStore, linkStore, pageCreator)
	var workerUseCase interface {
		Run(context.Context) error
	}
	if pageCreator != nil {
		queue := scripturepostgres.NewTelegraphQueue(systemPool)
		publishedChapterReader := scripturepostgres.NewPublishedChapterReader(systemPool)
		workerUseCase = scriptureapp.NewTelegraphWorker(
			queue,
			chapterPublisherUseCase,
			publishedChapterReader,
			logger,
			2,
		)
	} else {
		logger.Warn("ссылки на полные главы не публикуются: переменная TELEGRAPH_ACCESS_TOKEN не задана; готовые ссылки останутся доступны")
	}

	scriptureModule := scriptureapi.NewScripture(
		newScriptureChapterProviderAdapter(chapterService),
		newScriptureTelegraphProviderAdapter(chapterPublisherUseCase),
		workerUseCase,
	)
	chapterPublisher := telegrambot.NewScriptureChapterPublisher(scriptureModule)
	if workerUseCase != nil {
		worker := telegrambot.NewScriptureTelegraphWorker(scriptureModule)
		chapterWorkerDone = make(chan struct{})
		go func() {
			defer close(chapterWorkerDone)
			if err := worker.Run(ctx); err != nil {
				componentErrors <- fmt.Errorf("Scripture Telegraph worker: %w", err)
			}
		}()
	}

	bot := telegrambot.NewBotWithChapterPublisherAndConversationsAndStaffTelegramAndStudentReferrals(
		api, services.studentRegistrar, services.catalog, services.learning,
		logger, chapterPublisher, services.conversations, services.staffTelegram, services.staffReferral,
	)
	bot.SetStudentAssignmentProvisioner(services.mentorshipAPI)
	bot.SetUpdateDeduplicator(repository.NewTelegramUpdateDeduplicator(systemPool))
	if err := bot.SetWebAppURL(os.Getenv("TELEGRAM_WEBAPP_URL")); err != nil {
		return nil, chapterWorkerDone, err
	}
	if err := bot.ConfigureUpdateWorkerPool(cfg.TelegramUpdateWorkers, cfg.TelegramUpdateQueueCapacity); err != nil {
		close(botDone)
		componentErrors <- fmt.Errorf("конфигурация пула Telegram updates: %w", err)
	} else {
		go func() {
			defer close(botDone)
			if err := bot.Run(ctx); err != nil {
				componentErrors <- fmt.Errorf("Telegram-бот: %w", err)
			}
		}()
	}
	logger.Info("Telegram-бот и приём обновлений запущены")
	return botDone, chapterWorkerDone, nil
}

func startNotificationTelegramBot(
	ctx context.Context,
	token string,
	systemPool *pgxpool.Pool,
	services *applicationServices,
	logger *slog.Logger,
	componentErrors chan<- error,
) (*telegrambot.HTTPClient, chan struct{}) {
	api := telegrambot.NewHTTPClient(token)
	bot := telegrambot.NewNotificationBot(api, services.staffTelegram, logger)
	bot.SetUpdateDeduplicator(repository.NewTelegramUpdateDeduplicatorForBot(systemPool, "notifications"))
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := bot.Run(ctx); err != nil {
			componentErrors <- fmt.Errorf("Telegram-бот уведомлений: %w", err)
		}
	}()
	logger.Info("Telegram-бот уведомлений и обработчик привязки запущены")
	return api, done
}

func startDeliveryWorker(
	ctx context.Context,
	services *applicationServices,
	primaryAPI *telegrambot.HTTPClient,
	notificationAPI *telegrambot.HTTPClient,
	logger *slog.Logger,
	componentErrors chan<- error,
) chan struct{} {
	done := make(chan struct{})
	worker := telegrambot.NewDeliveryWorker(
		services.conversations, primaryAPI, logger,
	)
	worker.SetNotificationAPI(notificationAPI)
	worker.SetPanelURL(os.Getenv("STAFF_PANEL_URL"))
	go func() {
		defer close(done)
		if err := worker.Run(ctx); err != nil {
			componentErrors <- fmt.Errorf("Telegram delivery worker: %w", err)
		}
	}()
	logger.Info("Worker доставки Telegram запущен", "primary_bot_enabled", primaryAPI != nil, "notification_bot_enabled", notificationAPI != nil)
	return done
}

func startStaffNotificationWorker(
	ctx context.Context,
	services *applicationServices,
	notificationAPI *telegrambot.HTTPClient,
	logger *slog.Logger,
	componentErrors chan<- error,
) chan struct{} {
	done := make(chan struct{})
	worker := telegrambot.NewStaffNotificationWorker(
		services.staffTelegram, notificationAPI, logger,
	)
	go func() {
		defer close(done)
		if err := worker.Run(ctx); err != nil {
			componentErrors <- fmt.Errorf("worker уведомлений сотрудников: %w", err)
		}
	}()
	logger.Info("Worker событийных уведомлений сотрудников запущен")
	return done
}
