package main

import (
	"log/slog"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/config"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/repository"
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

	services, err := newApplicationServices(cfg, pools, keys.referralHMAC)
	if err != nil {
		return err
	}

	telegram := newTelegramRuntime(cfg)

	if err := services.configureStaffServices(
		repository.NewStaffAuthRepository(pools.System),
		keys.mfaEncryption,
	); err != nil {
		return err
	}

	services.identityAccess, err = newIdentityAccessServices(cfg, pools, redisClient, keys.mfaEncryption)
	if err != nil {
		return err
	}

	server := newHTTPServer(cfg, logger, pools, redisClient, services, telegram.botUsernameProvider, limiters)
	return runApplication(server, cfg, logger, pools, services, telegram)
}
