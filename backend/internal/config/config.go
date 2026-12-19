package config

import (
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config содержит настройки HTTP-сервера, Telegram-бота и подключения к PostgreSQL.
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

type RedisConfig struct {
	Addr           string
	Password       string
	DB             int
	ConnectTimeout time.Duration
}

// DatabaseConfig содержит параметры пула PostgreSQL.
type DatabaseConfig struct {
	Host           string
	Port           uint16
	Name           string
	User           string
	Password       string
	SystemPassword string
	SSLMode        string
	ConnectTimeout time.Duration
	MaxConns       int32
	MinConns       int32
}

// Load читает настройки из переменных окружения и проверяет их согласованность.
func Load() (Config, error) {
	return load(os.LookupEnv)
}

func load(lookup func(string) (string, bool)) (Config, error) {
	var cfg Config
	var err error

	cfg.HTTPAddr = stringValue(lookup, "HTTP_ADDR", ":8080")
	if err := validateListenAddress(cfg.HTTPAddr); err != nil {
		return Config{}, fmt.Errorf("HTTP_ADDR: %w", err)
	}

	if cfg.HTTPReadTimeout, err = durationValue(lookup, "HTTP_READ_TIMEOUT", 15*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.HTTPReadHeaderTimeout, err = durationValue(lookup, "HTTP_READ_HEADER_TIMEOUT", 5*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.HTTPWriteTimeout, err = durationValue(lookup, "HTTP_WRITE_TIMEOUT", 15*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.HTTPIdleTimeout, err = durationValue(lookup, "HTTP_IDLE_TIMEOUT", 60*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.TrustedProxyCIDRs, err = cidrListValue(lookup, "TRUSTED_PROXY_CIDRS"); err != nil {
		return Config{}, err
	}

	cfg.TelegramBotToken = strings.TrimSpace(stringValue(lookup, "TELEGRAM_BOT_TOKEN", ""))
	cfg.NotificationTelegramBotToken = strings.TrimSpace(stringValue(lookup, "NOTIFICATION_TELEGRAM_BOT_TOKEN", ""))
	if cfg.TelegramBotToken != "" && cfg.TelegramBotToken == cfg.NotificationTelegramBotToken {
		return Config{}, fmt.Errorf("NOTIFICATION_TELEGRAM_BOT_TOKEN must be different from TELEGRAM_BOT_TOKEN")
	}

	if cfg.CuratorReminderFirstAfter, err = durationValue(lookup, "CURATOR_REMINDER_FIRST_AFTER", 4*time.Hour); err != nil {
		return Config{}, err
	}
	if cfg.CuratorReminderSecondAfter, err = durationValue(lookup, "CURATOR_REMINDER_SECOND_AFTER", 24*time.Hour); err != nil {
		return Config{}, err
	}
	if cfg.CuratorEscalationAfter, err = durationValue(lookup, "CURATOR_ESCALATION_AFTER", 48*time.Hour); err != nil {
		return Config{}, err
	}
	if cfg.CuratorReminderSecondAfter <= cfg.CuratorReminderFirstAfter {
		return Config{}, fmt.Errorf("CURATOR_REMINDER_SECOND_AFTER must be greater than CURATOR_REMINDER_FIRST_AFTER")
	}
	if cfg.CuratorEscalationAfter <= cfg.CuratorReminderSecondAfter {
		return Config{}, fmt.Errorf("CURATOR_ESCALATION_AFTER must be greater than CURATOR_REMINDER_SECOND_AFTER")
	}

	cfg.Redis.Addr = strings.TrimSpace(stringValue(lookup, "REDIS_ADDR", "localhost:6379"))
	host, redisPort, redisAddrErr := net.SplitHostPort(cfg.Redis.Addr)
	parsedRedisPort, parsedRedisPortErr := strconv.Atoi(redisPort)
	if redisAddrErr != nil || host == "" || parsedRedisPortErr != nil || parsedRedisPort < 1 || parsedRedisPort > 65535 {
		return Config{}, fmt.Errorf("REDIS_ADDR must be a valid host:port address")
	}
	cfg.Redis.Password = stringValue(lookup, "REDIS_PASSWORD", "")
	if strings.TrimSpace(cfg.Redis.Password) == "" {
		return Config{}, fmt.Errorf("REDIS_PASSWORD is required")
	}
	redisDB, err := intValue(lookup, "REDIS_DB", 0)
	if err != nil {
		return Config{}, err
	}
	if redisDB < 0 || redisDB > 15 {
		return Config{}, fmt.Errorf("REDIS_DB must be between 0 and 15")
	}
	cfg.Redis.DB = redisDB
	if cfg.Redis.ConnectTimeout, err = durationValue(lookup, "REDIS_CONNECT_TIMEOUT", 3*time.Second); err != nil {
		return Config{}, err
	}

	cfg.Database.Host = strings.TrimSpace(stringValue(lookup, "DATABASE_HOST", ""))
	cfg.Database.Name = strings.TrimSpace(stringValue(lookup, "DATABASE_NAME", ""))
	cfg.Database.User = strings.TrimSpace(stringValue(lookup, "DATABASE_USER", ""))
	cfg.Database.Password = stringValue(lookup, "DATABASE_PASSWORD", "")
	cfg.Database.SystemPassword = stringValue(lookup, "DATABASE_SYSTEM_PASSWORD", "")
	if cfg.Database.Host == "" {
		return Config{}, fmt.Errorf("DATABASE_HOST is required")
	}
	if cfg.Database.Name == "" {
		return Config{}, fmt.Errorf("DATABASE_NAME is required")
	}
	if cfg.Database.User == "" {
		return Config{}, fmt.Errorf("DATABASE_USER is required")
	}
	if cfg.Database.User != "bible_runtime" {
		return Config{}, fmt.Errorf("DATABASE_USER must be bible_runtime; trusted operations use the separate bible_system account")
	}
	if strings.TrimSpace(cfg.Database.Password) == "" {
		return Config{}, fmt.Errorf("DATABASE_PASSWORD is required")
	}
	if strings.TrimSpace(cfg.Database.SystemPassword) == "" {
		return Config{}, fmt.Errorf("DATABASE_SYSTEM_PASSWORD is required")
	}
	if cfg.Database.SystemPassword == cfg.Database.Password {
		return Config{}, fmt.Errorf("DATABASE_SYSTEM_PASSWORD must differ from DATABASE_PASSWORD")
	}

	port, err := intValue(lookup, "DATABASE_PORT", 5432)
	if err != nil {
		return Config{}, err
	}
	if port < 1 || port > 65535 {
		return Config{}, fmt.Errorf("DATABASE_PORT must be between 1 and 65535")
	}
	cfg.Database.Port = uint16(port)

	cfg.Database.SSLMode = stringValue(lookup, "DATABASE_SSLMODE", "disable")
	switch cfg.Database.SSLMode {
	case "disable", "allow", "prefer", "require", "verify-ca", "verify-full":
	default:
		return Config{}, fmt.Errorf("DATABASE_SSLMODE must be one of disable, allow, prefer, require, verify-ca, verify-full")
	}

	if cfg.Database.ConnectTimeout, err = durationValue(lookup, "DATABASE_CONNECT_TIMEOUT", 5*time.Second); err != nil {
		return Config{}, err
	}

	maxConns, err := intValue(lookup, "DATABASE_MAX_CONNS", 10)
	if err != nil {
		return Config{}, err
	}
	minConns, err := intValue(lookup, "DATABASE_MIN_CONNS", 1)
	if err != nil {
		return Config{}, err
	}
	if maxConns < 2 || maxConns > 1000 {
		return Config{}, fmt.Errorf("DATABASE_MAX_CONNS must be between 2 and 1000")
	}
	if minConns < 0 || minConns > maxConns {
		return Config{}, fmt.Errorf("DATABASE_MIN_CONNS must be between 0 and DATABASE_MAX_CONNS")
	}
	cfg.Database.MaxConns = int32(maxConns)
	cfg.Database.MinConns = int32(minConns)

	defaultWorkers := defaultTelegramUpdateWorkers(maxConns)
	if cfg.TelegramUpdateWorkers, err = intValue(lookup, "TELEGRAM_UPDATE_WORKERS", defaultWorkers); err != nil {
		return Config{}, err
	}
	if cfg.TelegramUpdateWorkers < 1 || cfg.TelegramUpdateWorkers > 32 {
		return Config{}, fmt.Errorf("TELEGRAM_UPDATE_WORKERS must be between 1 and 32")
	}
	if cfg.TelegramUpdateWorkers > maxConns {
		return Config{}, fmt.Errorf("TELEGRAM_UPDATE_WORKERS must not exceed DATABASE_MAX_CONNS")
	}
	if cfg.TelegramUpdateQueueCapacity, err = intValue(lookup, "TELEGRAM_UPDATE_QUEUE_CAPACITY", 16); err != nil {
		return Config{}, err
	}
	if cfg.TelegramUpdateQueueCapacity < 1 || cfg.TelegramUpdateQueueCapacity > 256 {
		return Config{}, fmt.Errorf("TELEGRAM_UPDATE_QUEUE_CAPACITY must be between 1 and 256")
	}

	return cfg, nil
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

func stringValue(lookup func(string) (string, bool), key, fallback string) string {
	value, ok := lookup(key)
	if !ok {
		return fallback
	}
	return value
}

func durationValue(lookup func(string) (string, bool), key string, fallback time.Duration) (time.Duration, error) {
	value := strings.TrimSpace(stringValue(lookup, key, ""))
	if value == "" {
		return fallback, nil
	}

	duration, err := time.ParseDuration(value)
	if err != nil || duration <= 0 {
		return 0, fmt.Errorf("%s must be a positive duration such as 5s or 1m", key)
	}
	return duration, nil
}

func cidrListValue(lookup func(string) (string, bool), key string) ([]*net.IPNet, error) {
	value := strings.TrimSpace(stringValue(lookup, key, ""))
	if value == "" {
		return nil, nil
	}

	entries := strings.Split(value, ",")
	networks := make([]*net.IPNet, 0, len(entries))
	for _, entry := range entries {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			return nil, fmt.Errorf("%s must be a comma-separated list of valid proxy CIDRs", key)
		}
		_, network, err := net.ParseCIDR(entry)
		if err != nil {
			return nil, fmt.Errorf("%s contains an invalid CIDR %q", key, entry)
		}
		prefix, bits := network.Mask.Size()
		if prefix != bits {
			return nil, fmt.Errorf("%s entries must identify individual proxy addresses with /32 or /128 masks", key)
		}
		networks = append(networks, network)
	}
	return networks, nil
}

func intValue(lookup func(string) (string, bool), key string, fallback int) (int, error) {
	value := strings.TrimSpace(stringValue(lookup, key, ""))
	if value == "" {
		return fallback, nil
	}

	parsed, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("%s must be an integer", key)
	}
	return parsed, nil
}

func validateListenAddress(address string) error {
	if strings.TrimSpace(address) != address || address == "" {
		return fmt.Errorf("must be a valid host:port address")
	}
	_, port, err := net.SplitHostPort(address)
	if err != nil || port == "" {
		return fmt.Errorf("must be a valid host:port address, for example :8080")
	}
	portNumber, err := strconv.Atoi(port)
	if err != nil || portNumber < 1 || portNumber > 65535 {
		return fmt.Errorf("port must be between 1 and 65535")
	}
	return nil
}
