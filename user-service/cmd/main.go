package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"os/signal"
	"syscall"
	"time"

	_ "time/tzdata"

	auth "github.com/Quantum103/Tele_arch/user-service/internal/clients/auth"
	lessonsclient "github.com/Quantum103/Tele_arch/user-service/internal/clients/lessons"
	"github.com/Quantum103/Tele_arch/user-service/internal/config"
	"github.com/Quantum103/Tele_arch/user-service/internal/database"
	"github.com/Quantum103/Tele_arch/user-service/internal/httpapi"
	repo "github.com/Quantum103/Tele_arch/user-service/internal/repo"
	"github.com/Quantum103/Tele_arch/user-service/internal/service"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	cfg, err := config.Load()
	if err != nil {
		logger.Error("configuration error", "error", err)
		os.Exit(1)
	}

	startupCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	pools, err := database.Open(startupCtx, cfg.Database)
	cancel()
	if err != nil {
		logger.Error("database startup failed", "error", err)
		os.Exit(1)
	}
	defer pools.Close()

	authClient := auth.New(cfg.AuthServiceURL, cfg.AuthServiceToken)
	signedExecutor, err := repo.NewSignedDatabaseExecutor(
		pools.Runtime,
		cfg.Database.RLSContextKey,
		cfg.Database.RLSContextKeyID,
		authClient,
	)
	if err != nil {
		logger.Error("database RLS signer configuration failed", "error", err)
		pools.Close()
		os.Exit(1)
	}

	studentsRepo := repo.NewStudentRepositoryWithExecutor(signedExecutor)
	staffRepo, err := repo.NewStaffManagementRepositoryWithReferralHMACKey(signedExecutor, cfg.ReferralHMACKey)
	if err != nil {
		logger.Error("staff repository configuration failed", "error", err)
		pools.Close()
		os.Exit(1)
	}
	referralBackfillCtx, referralBackfillCancel := context.WithTimeout(context.Background(), 15*time.Second)
	err = staffRepo.BackfillLegacyReferralCodes(repo.WithUserServiceRLSContext(referralBackfillCtx))
	referralBackfillCancel()
	if err != nil {
		logger.Error("legacy staff referral code backfill failed", "error", err)
		pools.Close()
		os.Exit(1)
	}

	if cfg.BootstrapAdminEmail != "" {
		bootstrapCtx, bootstrapCancel := context.WithTimeout(context.Background(), 30*time.Second)
		bootstrap, bootstrapErr := authClient.BootstrapAdministrator(
			bootstrapCtx,
			cfg.BootstrapAdminEmail,
			cfg.BootstrapAdminPassword,
		)
		if bootstrapErr == nil && bootstrap.Initialized {
			displayName := strings.SplitN(bootstrap.LoginEmail, "@", 2)[0]
			if displayName == "" {
				displayName = "Administrator"
			}
			serviceCtx := repo.WithUserServiceRLSContext(bootstrapCtx)
			bootstrapErr = staffRepo.EnsureStaffBusinessProfileProjection(
				serviceCtx, bootstrap.StaffID, displayName,
			)
			if bootstrapErr == nil {
				bootstrapErr = staffRepo.SyncStaffAuthorizationProjectionWithPermissions(
					serviceCtx,
					bootstrap.StaffID,
					bootstrap.AuthStatus,
					bootstrap.RoleCodes,
					bootstrap.Permissions,
					bootstrap.AuthorizationRevision,
					bootstrap.LoginEmail,
				)
			}
			if bootstrapErr == nil {
				logger.Info(
					"bootstrap administrator synchronized",
					"staff_id", bootstrap.StaffID,
					"created", bootstrap.Created,
				)
			}
		} else if bootstrapErr == nil {
			logger.Info("bootstrap administrator skipped because Auth already has an administrator assignment")
		}
		bootstrapCancel()
		if bootstrapErr != nil {
			logger.Error("bootstrap administrator initialization failed", "error", bootstrapErr)
			pools.Close()
			os.Exit(1)
		}
	}

	conversationRepo := repo.NewConversationRepositoryWithExecutor(signedExecutor)
	telegramRepo := repo.NewStaffTelegramRepository(signedExecutor)
	eventRepo := repo.NewStaffEventNotificationRepository(signedExecutor)
	conversationDeliveryRepo := repo.NewConversationDeliveryRepository(signedExecutor)
	updateReceiptRepo := repo.NewTelegramUpdateReceiptRepository(signedExecutor)

	conversationService := service.NewConversationService(conversationRepo)
	studentService := service.NewStudentService(studentsRepo)
	lessonsClient := lessonsclient.New(cfg.LessonsServiceURL, cfg.LessonsServiceToken)
	staffManagementService := service.NewStaffManagementServiceWithAuth(staffRepo, authClient)
	referralService := service.NewStaffReferralService(staffRepo, conversationService)
	referralService.SetLessonReferralCatalog(lessonsClient)
	staffTelegramService := service.NewStaffTelegramService(telegramRepo)

	handler, closeWebSockets := httpapi.NewWithShutdown(httpapi.Dependencies{
		Auth: authClient,
		Lessons: lessonsClient,
		Students: studentService,
		Management: staffManagementService,
		Conversations: conversationService,
		Referrals: referralService,
		StaffTelegram: staffTelegramService,
		NotificationEvents: eventRepo,
		ConversationDeliveries: conversationDeliveryRepo,
		TelegramUpdateReceipts: updateReceiptRepo,
		ReadyCheck: func(ctx context.Context) error {
			if err := pools.Runtime.Ping(ctx); err != nil {
				return fmt.Errorf("user_runtime database: %w", err)
			}
			if err := database.CheckUserReadiness(ctx, pools.Runtime); err != nil {
				return fmt.Errorf("User PostgreSQL schema readiness: %w", err)
			}
			if err := authClient.CheckReady(ctx); err != nil {
				return fmt.Errorf("Auth service: %w", err)
			}
			return nil
		},
		Audit: staffRepo,
		InternalServiceTokens: cfg.InternalServiceTokens,
		CookieSecure: cfg.CookieSecure,
		BotUsername: cfg.TelegramBotUsername,
		TrustedProxyCIDRs: cfg.TrustedProxyCIDRs,
	})
	server := &http.Server{
		Addr: cfg.HTTPAddr,
		Handler: handler,
		ReadTimeout: cfg.ReadTimeout,
		ReadHeaderTimeout: cfg.ReadHeaderTimeout,
		IdleTimeout: cfg.IdleTimeout,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	errCh := make(chan error, 1)
	go func() {
		logger.Info("User Service listening", "address", cfg.HTTPAddr)
		errCh <- server.ListenAndServe()
	}()

	select {
	case <-ctx.Done():
		if err := closeWebSockets(); err != nil {
			logger.Warn("close active WebSocket connections", "error", err)
		}
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 15*time.Second)
		shutdownErr := server.Shutdown(shutdownCtx)
		shutdownCancel()
		if shutdownErr != nil {
			logger.Error("graceful shutdown failed; forcing HTTP server close", "error", shutdownErr)
			_ = server.Close()
		}
		serveErr := <-errCh
		if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			logger.Error("HTTP server stopped", "error", serveErr)
			pools.Close()
			os.Exit(1)
		}
		if shutdownErr != nil {
			pools.Close()
			os.Exit(1)
		}
	case serveErr := <-errCh:
		if closeErr := closeWebSockets(); closeErr != nil {
			logger.Warn("close active WebSocket connections", "error", closeErr)
		}
		if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			logger.Error("HTTP server failed", "error", serveErr)
			pools.Close()
			os.Exit(1)
		}
	}
}
