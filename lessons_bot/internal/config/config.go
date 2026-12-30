package config

import (
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

 "github.com/Quantum103/Tele_arch/shared/pkg/servicehttp"
)

type Config struct {
	TelegramBotToken string
	TelegramWebAppURL string
	UserServiceURL string
	LessonsServiceURL string
	UserServiceToken string
 LessonsServiceToken string
 InternalServiceToken string // deprecated; not used
	HTTPAddr string
	HTTPTimeout time.Duration
	UpdateWorkers int
	UpdateQueueCapacity int
}

func Load() (Config, error) {
	userServiceToken, err := envValueOrFile("USER_SERVICE_TOKEN", "USER_SERVICE_TOKEN_FILE")
	if err != nil {
		return Config{}, fmt.Errorf("load User Service peer credential: %w", err)
	}
	lessonsServiceToken, err := envValueOrFile("LESSONS_SERVICE_TOKEN", "LESSONS_SERVICE_TOKEN_FILE")
	if err != nil {
		return Config{}, fmt.Errorf("load Lessons Service peer credential: %w", err)
	}
	cfg := Config{
		TelegramBotToken: strings.TrimSpace(os.Getenv("TELEGRAM_BOT_TOKEN")),
		TelegramWebAppURL: strings.TrimSpace(os.Getenv("TELEGRAM_WEBAPP_URL")),
		UserServiceURL: strings.TrimSpace(os.Getenv("USER_SERVICE_URL")),
		LessonsServiceURL: strings.TrimSpace(os.Getenv("LESSONS_SERVICE_URL")),
		UserServiceToken: strings.TrimSpace(userServiceToken),
		LessonsServiceToken: strings.TrimSpace(lessonsServiceToken),
		HTTPAddr: strings.TrimSpace(os.Getenv("LESSONS_BOT_HTTP_ADDR")),
		HTTPTimeout: 10 * time.Second,
		UpdateWorkers: 4,
		UpdateQueueCapacity: 16,
	}
	if cfg.TelegramBotToken == "" { return Config{}, fmt.Errorf("TELEGRAM_BOT_TOKEN is required") }
	if err := servicehttp.ValidateInternalServiceTokens(map[string]string{"user-service": cfg.UserServiceToken, "lessons": cfg.LessonsServiceToken}); err != nil { return Config{}, fmt.Errorf("Lessons Bot outbound peer credentials: %w", err) }
	if err := validateServiceURL("USER_SERVICE_URL", cfg.UserServiceURL); err != nil { return Config{}, err }
	if err := validateServiceURL("LESSONS_SERVICE_URL", cfg.LessonsServiceURL); err != nil { return Config{}, err }
	if cfg.HTTPAddr == "" { cfg.HTTPAddr = ":8085" }
	if raw := strings.TrimSpace(os.Getenv("LESSONS_BOT_HTTP_TIMEOUT")); raw != "" {
		value, err := time.ParseDuration(raw)
		if err != nil || value < time.Second || value > time.Minute {
			return Config{}, fmt.Errorf("LESSONS_BOT_HTTP_TIMEOUT must be between 1s and 1m")
		}
		cfg.HTTPTimeout = value
	}
	var err error
	if cfg.UpdateWorkers, err = intEnv("TELEGRAM_UPDATE_WORKERS", cfg.UpdateWorkers); err != nil { return Config{}, err }
	if cfg.UpdateWorkers < 1 || cfg.UpdateWorkers > 32 { return Config{}, fmt.Errorf("TELEGRAM_UPDATE_WORKERS must be between 1 and 32") }
	if cfg.UpdateQueueCapacity, err = intEnv("TELEGRAM_UPDATE_QUEUE_CAPACITY", cfg.UpdateQueueCapacity); err != nil { return Config{}, err }
	if cfg.UpdateQueueCapacity < 1 || cfg.UpdateQueueCapacity > 256 { return Config{}, fmt.Errorf("TELEGRAM_UPDATE_QUEUE_CAPACITY must be between 1 and 256") }
	if cfg.TelegramWebAppURL != "" {
		u, parseErr := url.Parse(cfg.TelegramWebAppURL)
		if parseErr != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Fragment != "" {
			return Config{}, fmt.Errorf("TELEGRAM_WEBAPP_URL must be an absolute HTTPS URL without credentials or fragment")
		}
	}
	return cfg, nil
}

func envValueOrFile(envName, fileEnvName string) (string, error) {
	path := strings.TrimSpace(os.Getenv(fileEnvName))
	if path == "" {
		return strings.TrimSpace(os.Getenv(envName)), nil
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("%s: cannot read secret file: %w", fileEnvName, err)
	}
	value := strings.TrimSpace(string(content))
	if value == "" {
		return "", fmt.Errorf("%s points to an empty file", fileEnvName)
	}
	return value, nil
}

func validateServiceURL(name, raw string) error {
	if raw == "" { return fmt.Errorf("%s is required", name) }
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("%s must be an absolute HTTP(S) base URL without credentials, query, or fragment", name)
	}
	return nil
}

func intEnv(name string, fallback int) (int, error) {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" { return fallback, nil }
	value, err := strconv.Atoi(raw)
	if err != nil { return 0, fmt.Errorf("%s must be an integer", name) }
	return value, nil
}
