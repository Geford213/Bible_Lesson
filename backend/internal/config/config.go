package config

import (
	"net"
	"os"
	"time"
)

// Config is the single public configuration object shared by backend components.
type Config struct {
	HTTPAddr                     string
	TrustedProxyCIDRs            []*net.IPNet
	HTTPReadTimeout              time.Duration
	HTTPReadHeaderTimeout        time.Duration
	HTTPWriteTimeout             time.Duration
	HTTPIdleTimeout              time.Duration
	TelegramBotToken             string
	NotificationTelegramBotToken string
	TelegramUpdateWorkers        int
	TelegramUpdateQueueCapacity  int
	CuratorReminderFirstAfter    time.Duration
	CuratorReminderSecondAfter   time.Duration
	CuratorEscalationAfter       time.Duration
	Database                     DatabaseConfig
	Redis                        RedisConfig
}

// Load reads environment settings and validates their consistency.
func Load() (Config, error) {
	return load(os.LookupEnv)
}

func load(lookup func(string) (string, bool)) (Config, error) {
	var cfg Config

	// Keep the validation order stable: callers receive the same first error
	// when more than one group contains an invalid setting.
	if err := loadHTTPConfig(lookup, &cfg); err != nil {
		return Config{}, err
	}
	if err := loadTelegramSettings(lookup, &cfg); err != nil {
		return Config{}, err
	}
	if err := loadRedisConfig(lookup, &cfg); err != nil {
		return Config{}, err
	}
	if err := loadDatabaseConfig(lookup, &cfg); err != nil {
		return Config{}, err
	}
	if err := loadTelegramWorkerPoolConfig(lookup, &cfg); err != nil {
		return Config{}, err
	}

	return cfg, nil
}
