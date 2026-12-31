package config

import (
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/Quantum103/Tele_arch/shared/pkg/rlscontext"
	"github.com/Quantum103/Tele_arch/shared/pkg/servicehttp"
)

type Config struct {
	HTTPAddr              string
	DatabaseURL           string
	CookieSecure          bool
	InternalServiceTokens map[string]string
	InternalServiceToken  string // deprecated; not used for internal authentication
	MFAEncryptionKey      []byte
	ActorContextKey       []byte
	ActorContextKeyID     string
	TelegramBotToken      string
	RedisAddr             string
	RedisPassword         string
	RedisDB               int
	TrustedProxyCIDRs     []*net.IPNet
}

var actorContextKeyIDPattern = regexp.MustCompile(`^[0-9a-f]{16}$`)

func Load() (Config, error) {
	databaseURL, err := envValueOrFile("AUTH_DATABASE_URL", "AUTH_DATABASE_URL_FILE")
	if err != nil {
		return Config{}, fmt.Errorf("load Auth database credentials: %w", err)
	}

	actorKeyPath := strings.TrimSpace(os.Getenv("AUTH_ACTOR_CONTEXT_HMAC_KEY_FILE"))
	if actorKeyPath == "" {
		return Config{}, fmt.Errorf("AUTH_ACTOR_CONTEXT_HMAC_KEY_FILE is required")
	}
	actorKey, err := rlscontext.LoadKeyFile(actorKeyPath)
	if err != nil {
		return Config{}, fmt.Errorf("load Auth actor RLS signing key: %w", err)
	}

	actorKeyIDPath := strings.TrimSpace(os.Getenv("AUTH_ACTOR_CONTEXT_KEY_ID_FILE"))
	if actorKeyIDPath == "" {
		return Config{}, fmt.Errorf("AUTH_ACTOR_CONTEXT_KEY_ID_FILE is required")
	}
	actorKeyID, err := readActorContextKeyID(actorKeyIDPath)
	if err != nil {
		return Config{}, err
	}

	mfaKeyValue, err := envValueOrFile("AUTH_MFA_ENCRYPTION_KEY", "AUTH_MFA_ENCRYPTION_KEY_FILE")
	if err != nil {
		return Config{}, fmt.Errorf("load Auth MFA encryption key: %w", err)
	}
	mfaKey, err := decodeMFAEncryptionKey(mfaKeyValue)
	if err != nil {
		return Config{}, err
	}

	authTokenUserService, err := envValueOrFile("AUTH_TOKEN_USER_SERVICE", "AUTH_TOKEN_USER_SERVICE_FILE")
	if err != nil {
		return Config{}, fmt.Errorf("load Auth peer credential for User Service: %w", err)
	}
	authTokenLessons, err := envValueOrFile("AUTH_TOKEN_LESSONS", "AUTH_TOKEN_LESSONS_FILE")
	if err != nil {
		return Config{}, fmt.Errorf("load Auth peer credential for Lessons: %w", err)
	}
	authTokenImportDOCX, err := envValueOrFile("AUTH_TOKEN_IMPORTDOCX", "AUTH_TOKEN_IMPORTDOCX_FILE")
	if err != nil {
		return Config{}, fmt.Errorf("load Auth peer credential for importDOCX: %w", err)
	}

	cfg := Config{
		HTTPAddr:          env("AUTH_SERVICE_HTTP_ADDR", ":8081"),
		DatabaseURL:       databaseURL,
		ActorContextKey:   actorKey,
		ActorContextKeyID: actorKeyID,
		MFAEncryptionKey:  mfaKey,
		CookieSecure:      true,
		RedisAddr:         env("REDIS_ADDR", "redis:6379"),
		RedisPassword:     os.Getenv("REDIS_PASSWORD"),
	}
	if raw := strings.TrimSpace(os.Getenv("AUTH_COOKIE_SECURE")); raw != "" {
		value, err := strconv.ParseBool(raw)
		if err != nil {
			return Config{}, fmt.Errorf("AUTH_COOKIE_SECURE: %w", err)
		}
		cfg.CookieSecure = value
	}
	cfg.InternalServiceTokens = map[string]string{
		"user-service": strings.TrimSpace(authTokenUserService),
		"lessons":      strings.TrimSpace(authTokenLessons),
		"importdocx":   strings.TrimSpace(authTokenImportDOCX),
	}
	if err := servicehttp.ValidateInternalServiceTokens(cfg.InternalServiceTokens); err != nil {
		return Config{}, fmt.Errorf("AUTH internal peer credentials: %w", err)
	}
	cfg.TelegramBotToken = strings.TrimSpace(os.Getenv("TELEGRAM_BOT_TOKEN"))
	if raw := strings.TrimSpace(os.Getenv("REDIS_DB")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 0 {
			return Config{}, fmt.Errorf("REDIS_DB: expected a non-negative integer")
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

func decodeMFAEncryptionKey(raw string) ([]byte, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, fmt.Errorf("AUTH_MFA_ENCRYPTION_KEY or AUTH_MFA_ENCRYPTION_KEY_FILE is required")
	}
	key, err := base64.RawStdEncoding.DecodeString(raw)
	if err != nil {
		key, err = base64.StdEncoding.DecodeString(raw)
	}
	if err != nil || len(key) != 32 {
		return nil, fmt.Errorf("AUTH_MFA_ENCRYPTION_KEY must be a base64-encoded 32-byte key")
	}
	return key, nil
}

func env(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}

func readActorContextKeyID(path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", fmt.Errorf("inspect Auth actor context key ID file: %w", err)
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("Auth actor context key ID path must be a regular non-symlink file")
	}
	if info.Mode().Perm()&0027 != 0 {
		return "", fmt.Errorf("Auth actor context key ID file permissions are too broad")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read Auth actor context key ID file: %w", err)
	}
	value := strings.TrimSpace(string(raw))
	if !actorContextKeyIDPattern.MatchString(value) {
		return "", fmt.Errorf("Auth actor context key ID must contain 16 lowercase hexadecimal characters")
	}
	if _, err := hex.DecodeString(value); err != nil {
		return "", fmt.Errorf("Auth actor context key ID contains invalid hexadecimal data: %w", err)
	}
	return value, nil
}
