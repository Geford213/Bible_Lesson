package main

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/config"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/database"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/httpserver"
	"github.com/redis/go-redis/v9"
)

func newHTTPServer(
	cfg config.Config,
	logger *slog.Logger,
	pools *database.Pools,
	redisClient *redis.Client,
	services *applicationServices,
	botUsernameProvider httpserver.TelegramBotUsernameProvider,
	limiters applicationLimiters,
) *http.Server {
	return &http.Server{
		Addr: cfg.HTTPAddr,
		Handler: httpserver.WithTrustedProxyCIDRs(
			httpserver.NewHandlerWithTelegramMiniApp(
				httpserver.NewHandlerWithStaffAuthAndAuthoringAndManagementAndLoginLimiterAndConversationsAndTelegramAndCourseLearningAndReferralLinks(
					pools.System, logger, services.catalog,
					services.staffAuth,
					services.authoring,
					services.staffManagement,
					services.conversations, services.staffTelegram, services.curatorLearning,
					services.staffReferral, botUsernameProvider, limiters.login, true, limiters.staffAction,
				),
				httpserver.MiniAppDependencies{
					BotToken:      cfg.TelegramBotToken,
					Students:      services.student,
					Cabinet:       services.learning,
					Catalog:       services.catalog,
					Learning:      services.learning,
					Conversations: services.conversations,
					Sessions:      httpserver.NewRedisMiniAppSessionStore(redisClient),
					RateLimiter:   limiters.miniApp,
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
}

func startHTTPServer(server *http.Server, address string, logger *slog.Logger, componentErrors chan<- error) <-chan struct{} {
	serverDone := make(chan struct{})
	go func() {
		defer close(serverDone)
		logger.Info("HTTP-сервер запускается", "address", address)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			componentErrors <- fmt.Errorf("HTTP-сервер: %w", err)
		}
	}()
	return serverDone
}
