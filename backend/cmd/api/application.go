package main

import (
	"fmt"
	"log/slog"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/config"
)

func run(logger *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	keys, err := loadApplicationSecurityKeys()
	if err != nil {
		return err
	}

	pools, err := openDatabasePools(cfg)
	if err != nil {
		return err
	}
	defer pools.Close()

	if err := ensureInitialAdministrator(cfg, pools.Runtime, logger); err != nil {
		return err
	}

	redisClient, err := openRedisClient(cfg)
	if err != nil {
		return err
	}
	defer redisClient.Close()

	limiters := newApplicationLimiters(redisClient)

	identityAccess, err := newIdentityAccessServices(cfg, pools, redisClient, keys.mfaEncryption)
	if err != nil {
		return err
	}

	services, err := newApplicationServices(cfg, pools, keys.referralHMAC, identityAccess)
	if err != nil {
		return err
	}

	telegram := newTelegramRuntime(cfg)

	learningModule, err := newLearningModule(
		pools, services.identityAccess.StudentAccess, services.learningSnapshots,
		mentorshipCourseCoordinatorAdapter{module: services.mentorshipAPI},
	)
	if err != nil {
		return fmt.Errorf("настроить Learning: %w", err)
	}
	studentModules, err := newLearningStudentModules(
		pools, services.identityAccess.StudentAccess, services.learningContentAPI,
	)
	if err != nil {
		return fmt.Errorf("настроить Learning student persistence: %w", err)
	}
	services.learning = newProductionLearningAdapter(
		services.legacyLearning, learningModule, studentModules.student, studentModules.processing,
	)
	if services.learning == nil {
		return fmt.Errorf("настроить Learning: production adapter is incomplete")
	}

	server := newHTTPServer(cfg, logger, pools, redisClient, services, telegram.botUsernameProvider, limiters)
	return runApplication(server, cfg, logger, pools, services, telegram)
}
