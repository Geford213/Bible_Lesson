package config

import (
	"encoding/base64"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"

	"github.com/Quantum103/Tele_arch/shared/pkg/servicehttp"
)

type Config struct {
	HTTPAddr             string
	DatabaseURL          string
	CookieSecure         bool
	InternalServiceTokens map[string]string
	InternalServiceToken string // deprecated; not used for internal authentication
	MFAEncryptionKey     []byte
	TelegramBotToken     string
	RedisAddr            string
	RedisPassword        string
	RedisDB              int
	TrustedProxyCIDRs    []*net.IPNet
}

func Load() (Config, error) {
	databaseURL, err := envValueOrFile("AUTH_DATABASE_URL", "AUTH_DATABASE_URL_FILE")
	if err != nil { return Config{}, fmt.Errorf("load Auth database credentials: %w", err) }
	cfg := Config{
		HTTPAddr:      env("AUTH_SERVICE_HTTP_ADDR", ":8081"),
		DatabaseURL:   databaseURL,
		CookieSecure:  true,
		RedisAddr:     env("REDIS_ADDR", "redis:6379"),
		RedisPassword: os.Getenv("REDIS_PASSWORD"),
	}
	if raw := strings.TrimSpace(os.Getenv("AUTH_COOKIE_SECURE")); raw != "" {
		value, err := strconv.ParseBool(raw)
		if err != nil {
			return Config{}, fmt.Errorf("AUTH_COOKIE_SECURE: %w", err)
		}
		cfg.CookieSecure = value
	}
	cfg.InternalServiceTokens = map[string]string{
		"user-service": strings.TrimSpace(os.Getenv("AUTH_TOKEN_USER_SERVICE")),
		"lessons": strings.TrimSpace(os.Getenv("AUTH_TOKEN_LESSONS")),
		"importdocx": strings.TrimSpace(os.Getenv("AUTH_TOKEN_IMPORTDOCX")),
	}
	if err := servicehttp.ValidateInternalServiceTokens(cfg.InternalServiceTokens); err != nil {
		return Config{}, fmt.Errorf("AUTH internal peer credentials: %w", err)
	}
	cfg.TelegramBotToken = strings.TrimSpace(os.Getenv("TELEGRAM_BOT_TOKEN"))
	if raw := strings.TrimSpace(os.Getenv("AUTH_MFA_ENCRYPTION_KEY")); raw != "" {
		key, err := base64.RawStdEncoding.DecodeString(raw)
		if err != nil {
			key, err = base64.StdEncoding.DecodeString(raw)
		}
		if err != nil || len(key) != 32 {
			return Config{}, fmt.Errorf("AUTH_MFA_ENCRYPTION_KEY must be a base64-encoded 32-byte key")
		}
		cfg.MFAEncryptionKey = key
	}
	if raw := strings.TrimSpace(os.Getenv("REDIS_DB")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 0 {
			return Config{}, fmt.Errorf("REDIS_DB must be a non-negative integer")
		}
		cfg.RedisDB = value
	}
	proxyList := strings.TrimSpace(os.Getenv("TRUSTED_UPSTREAM_PROXY_CIDR"))
	if proxyList != "" {
		for _, raw := range strings.Split(proxyList, ",") {
			_, network, err := net.ParseCIDR(strings.TrimSpace(raw))
			if err != nil {
				return Config{}, fmt.Errorf("TRUSTED_UPSTREAM_PROXY_CIDR contains invalid CIDR %q: %w", raw, err)
			}
			cfg.TrustedProxyCIDRs = append(cfg.TrustedProxyCIDRs, network)
		}
	}
	return cfg, nil
}

func envValueOrFile(envName, fileEnvName string) (string, error) {
	path := strings.TrimSpace(os.Getenv(fileEnvName))
	if path == "" { return strings.TrimSpace(os.Getenv(envName)), nil }
	content, err := os.ReadFile(path)
	if err != nil { return "", fmt.Errorf("%s: cannot read secret file: %w", fileEnvName, err) }
	value := strings.TrimSpace(string(content))
	if value == "" { return "", fmt.Errorf("%s points to an empty file", fileEnvName) }
	return value, nil
}
func env(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}
