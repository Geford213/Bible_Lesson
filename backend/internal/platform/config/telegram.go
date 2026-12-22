package config

import (
	"fmt"
	"strings"
	"time"
)

func loadTelegramSettings(lookup func(string) (string, bool), cfg *Config) error {
	cfg.TelegramBotToken = strings.TrimSpace(stringValue(lookup, "TELEGRAM_BOT_TOKEN", ""))
	cfg.NotificationTelegramBotToken = strings.TrimSpace(stringValue(lookup, "NOTIFICATION_TELEGRAM_BOT_TOKEN", ""))
	if cfg.TelegramBotToken != "" && cfg.TelegramBotToken == cfg.NotificationTelegramBotToken {
		return fmt.Errorf("NOTIFICATION_TELEGRAM_BOT_TOKEN must be different from TELEGRAM_BOT_TOKEN")
	}

	var err error
	if cfg.CuratorReminderFirstAfter, err = durationValue(lookup, "CURATOR_REMINDER_FIRST_AFTER", 4*time.Hour); err != nil {
		return err
	}
	if cfg.CuratorReminderSecondAfter, err = durationValue(lookup, "CURATOR_REMINDER_SECOND_AFTER", 24*time.Hour); err != nil {
		return err
	}
	if cfg.CuratorEscalationAfter, err = durationValue(lookup, "CURATOR_ESCALATION_AFTER", 48*time.Hour); err != nil {
		return err
	}
	if cfg.CuratorReminderSecondAfter <= cfg.CuratorReminderFirstAfter {
		return fmt.Errorf("CURATOR_REMINDER_SECOND_AFTER must be greater than CURATOR_REMINDER_FIRST_AFTER")
	}
	if cfg.CuratorEscalationAfter <= cfg.CuratorReminderSecondAfter {
		return fmt.Errorf("CURATOR_ESCALATION_AFTER must be greater than CURATOR_REMINDER_SECOND_AFTER")
	}

	return nil
}

func loadTelegramWorkerPoolConfig(lookup func(string) (string, bool), cfg *Config) error {
	defaultWorkers := defaultTelegramUpdateWorkers(int(cfg.Database.MaxConns))
	var err error
	if cfg.TelegramUpdateWorkers, err = intValue(lookup, "TELEGRAM_UPDATE_WORKERS", defaultWorkers); err != nil {
		return err
	}
	if cfg.TelegramUpdateWorkers < 1 || cfg.TelegramUpdateWorkers > 32 {
		return fmt.Errorf("TELEGRAM_UPDATE_WORKERS must be between 1 and 32")
	}
	if int32(cfg.TelegramUpdateWorkers) > cfg.Database.MaxConns {
		return fmt.Errorf("TELEGRAM_UPDATE_WORKERS must not exceed DATABASE_MAX_CONNS")
	}
	if cfg.TelegramUpdateQueueCapacity, err = intValue(lookup, "TELEGRAM_UPDATE_QUEUE_CAPACITY", 16); err != nil {
		return err
	}
	if cfg.TelegramUpdateQueueCapacity < 1 || cfg.TelegramUpdateQueueCapacity > 256 {
		return fmt.Errorf("TELEGRAM_UPDATE_QUEUE_CAPACITY must be between 1 and 256")
	}

	return nil
}

// defaultTelegramUpdateWorkers leaves at least half the PostgreSQL pool for
// HTTP requests and background workers, while keeping the default small.
func defaultTelegramUpdateWorkers(maxDatabaseConnections int) int {
	workers := maxDatabaseConnections / 2
	if workers < 1 {
		return 1
	}
	if workers > 4 {
		return 4
	}
	return workers
}
