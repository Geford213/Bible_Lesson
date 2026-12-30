package config

import (
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"

 "github.com/Quantum103/Tele_arch/shared/pkg/servicehttp"
)

type Config struct {
	HTTPAddr                 string
	TelegramBotToken         string
	UserServiceBaseURL       string
	ConversationServiceURL   string
	UserServiceToken         string
	InternalServiceToken     string // deprecated; not used
	WorkerID                 string
	PanelURL                 string
	MaxInflight              int
}

func Load() (Config, error) {
	userServiceToken, err := envValueOrFile("USER_SERVICE_TOKEN", "USER_SERVICE_TOKEN_FILE")
	if err != nil {
		return Config{}, fmt.Errorf("load User Service peer credential: %w", err)
	}
	cfg := Config{
		HTTPAddr:               strings.TrimSpace(os.Getenv("NOTIFICATIONS_BOT_HTTP_ADDR")),
		TelegramBotToken:       strings.TrimSpace(os.Getenv("NOTIFICATION_TELEGRAM_BOT_TOKEN")),
		UserServiceBaseURL:     strings.TrimRight(strings.TrimSpace(os.Getenv("USER_SERVICE_BASE_URL")), "/"),
		ConversationServiceURL: strings.TrimRight(strings.TrimSpace(os.Getenv("CONVERSATIONS_SERVICE_BASE_URL")), "/"),
		UserServiceToken:       strings.TrimSpace(userServiceToken),
		WorkerID:               strings.TrimSpace(os.Getenv("NOTIFICATIONS_BOT_WORKER_ID")),
		PanelURL:               strings.TrimSpace(os.Getenv("STAFF_PANEL_URL")),
		MaxInflight:            1,
	}
	if cfg.HTTPAddr == "" {
		cfg.HTTPAddr = ":8086"
	}
	if cfg.TelegramBotToken == "" {
		return Config{}, fmt.Errorf("NOTIFICATION_TELEGRAM_BOT_TOKEN is required")
	}
	if err := servicehttp.ValidateInternalServiceTokens(map[string]string{"user-service": cfg.UserServiceToken}); err != nil {
		return Config{}, fmt.Errorf("Notifications Bot outbound peer credentials: %w", err)
	}
	if err := validateServiceURL(cfg.UserServiceBaseURL, "USER_SERVICE_BASE_URL"); err != nil {
		return Config{}, err
	}
	if err := validateServiceURL(cfg.ConversationServiceURL, "CONVERSATIONS_SERVICE_BASE_URL"); err != nil {
		return Config{}, err
	}
	if raw := strings.TrimSpace(os.Getenv("NOTIFICATIONS_BOT_MAX_INFLIGHT")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 || value > 16 {
			return Config{}, fmt.Errorf("NOTIFICATIONS_BOT_MAX_INFLIGHT must be between 1 and 16")
		}
		cfg.MaxInflight = value
	}
	if cfg.WorkerID == "" {
		host, _ := os.Hostname()
		if host == "" {
			host = "unknown-host"
		}
		cfg.WorkerID = fmt.Sprintf("notifications-bot:%s:%d", host, os.Getpid())
	}
	if cfg.PanelURL != "" {
		panel, err := url.Parse(cfg.PanelURL)
		if err != nil || (panel.Scheme != "https" && panel.Scheme != "http") || panel.Host == "" || panel.User != nil {
			return Config{}, fmt.Errorf("STAFF_PANEL_URL must be an absolute HTTP(S) URL without credentials")
		}
		cfg.PanelURL = panel.String()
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

func validateServiceURL(value, name string) error {
	parsed, err := url.Parse(value)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" ||
		parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return fmt.Errorf("%s must be an absolute HTTP(S) URL without credentials, query, or fragment", name)
	}
	return nil
}
