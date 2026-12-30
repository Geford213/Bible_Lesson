package config

import (
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net"
	"net/mail"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Quantum103/Tele_arch/shared/pkg/rlscontext"
	"github.com/Quantum103/Tele_arch/shared/pkg/servicehttp"
)

type Config struct {
	HTTPAddr string
	TelegramBotUsername string
	InternalServiceTokens map[string]string
	AuthServiceToken string
	LessonsServiceToken string
	InternalServiceToken string // deprecated; not used for internal authentication
	AuthServiceURL string
	LessonsServiceURL string
	BootstrapAdminEmail string
	BootstrapAdminPassword string
	CookieSecure bool
	TrustedProxyCIDRs []*net.IPNet
	Database DatabaseConfig
	ReferralHMACKey []byte
	ReadTimeout, ReadHeaderTimeout, WriteTimeout, IdleTimeout time.Duration
}

type DatabaseConfig struct {
	Host string
	Port uint16
	Name, User, Password, SSLMode string
	ConnectTimeout time.Duration
	MaxConns, MinConns int32
	RLSContextKey []byte
	RLSContextKeyID string
}

var contextKeyIDPattern = regexp.MustCompile(`^[0-9a-f]{16}$`)

func Load() (Config, error) {
	var c Config
	var err error
	c.HTTPAddr = env("USER_SERVICE_HTTP_ADDR", ":8082")
	c.TelegramBotUsername = strings.TrimPrefix(env("TELEGRAM_BOT_USERNAME", ""), "@")
	userTokenLessons, err := envValueOrFile("USER_TOKEN_LESSONS", "USER_TOKEN_LESSONS_FILE")
	if err != nil {
		return c, fmt.Errorf("load User peer credential for Lessons: %w", err)
	}
	userTokenLessonsBot, err := envValueOrFile("USER_TOKEN_LESSONS_BOT", "USER_TOKEN_LESSONS_BOT_FILE")
	if err != nil {
		return c, fmt.Errorf("load User peer credential for Lessons Bot: %w", err)
	}
	userTokenNotificationsBot, err := envValueOrFile("USER_TOKEN_NOTIFICATIONS_BOT", "USER_TOKEN_NOTIFICATIONS_BOT_FILE")
	if err != nil {
		return c, fmt.Errorf("load User peer credential for Notifications Bot: %w", err)
	}
	authServiceToken, err := envValueOrFile("AUTH_SERVICE_TOKEN", "AUTH_SERVICE_TOKEN_FILE")
	if err != nil {
		return c, fmt.Errorf("load Auth Service peer credential: %w", err)
	}
	lessonsServiceToken, err := envValueOrFile("LESSONS_SERVICE_TOKEN", "LESSONS_SERVICE_TOKEN_FILE")
	if err != nil {
		return c, fmt.Errorf("load Lessons Service peer credential: %w", err)
	}
	c.InternalServiceTokens = map[string]string{
		"lessons":           strings.TrimSpace(userTokenLessons),
		"lessons_bot":       strings.TrimSpace(userTokenLessonsBot),
		"notifications_bot": strings.TrimSpace(userTokenNotificationsBot),
	}
	if err := servicehttp.ValidateInternalServiceTokens(c.InternalServiceTokens); err != nil {
		return c, fmt.Errorf("User Service inbound peer credentials: %w", err)
	}
	c.AuthServiceToken = strings.TrimSpace(authServiceToken)
	c.LessonsServiceToken = strings.TrimSpace(lessonsServiceToken)
	allPeerTokens := map[string]string{
		"inbound:lessons": c.InternalServiceTokens["lessons"],
		"inbound:lessons_bot": c.InternalServiceTokens["lessons_bot"],
		"inbound:notifications_bot": c.InternalServiceTokens["notifications_bot"],
		"outbound:auth-service": c.AuthServiceToken,
		"outbound:lessons": c.LessonsServiceToken,
	}
	if err := servicehttp.ValidateInternalServiceTokens(allPeerTokens); err != nil {
		return c, fmt.Errorf("User Service peer credentials must all be strong and unique: %w", err)
	}
	c.AuthServiceURL = strings.TrimRight(env("AUTH_SERVICE_URL", "http://auth-service:8081"), "/")
	c.LessonsServiceURL = strings.TrimRight(os.Getenv("LESSONS_SERVICE_URL"), "/")
	c.BootstrapAdminEmail, c.BootstrapAdminPassword, err = parseBootstrapAdminConfig(
		os.Getenv("BOOTSTRAP_ADMIN_EMAIL"),
		os.Getenv("BOOTSTRAP_ADMIN_PASSWORD"),
	)
	if err != nil {
		return c, fmt.Errorf("bootstrap administrator configuration: %w", err)
	}
	c.CookieSecure = env("COOKIE_SECURE", "true") == "true"
	c.ReadTimeout = 15 * time.Second
	c.ReadHeaderTimeout = 5 * time.Second
	c.WriteTimeout = 30 * time.Second
	c.IdleTimeout = 60 * time.Second

	if raw := strings.TrimSpace(os.Getenv("TRUSTED_PROXY_CIDRS")); raw != "" {
		for _, part := range strings.Split(raw, ",") {
			_, network, err := net.ParseCIDR(strings.TrimSpace(part))
			if err != nil {
				return c, fmt.Errorf("invalid TRUSTED_PROXY_CIDRS: %w", err)
			}
			c.TrustedProxyCIDRs = append(c.TrustedProxyCIDRs, network)
		}
	}

	c.Database.Host = strings.TrimSpace(os.Getenv("DATABASE_HOST"))
	c.Database.Name = strings.TrimSpace(os.Getenv("DATABASE_NAME"))
	c.Database.User = env("DATABASE_USER", "user_runtime")
	password, err := envValueOrFile("DATABASE_PASSWORD", "DATABASE_PASSWORD_FILE")
	if err != nil {
		return c, fmt.Errorf("load DATABASE_PASSWORD: %w", err)
	}
	c.Database.Password = password
	c.Database.SSLMode = env("DATABASE_SSLMODE", "disable")
	if c.Database.Host == "" || c.Database.Name == "" || c.Database.User == "" || c.Database.Password == "" {
		return c, fmt.Errorf("DATABASE_HOST, DATABASE_NAME, DATABASE_USER and DATABASE_PASSWORD are required")
	}
	if c.Database.User != "user_runtime" {
		return c, fmt.Errorf("DATABASE_USER must be user_runtime")
	}

	port, err := strconv.Atoi(env("DATABASE_PORT", "5432"))
	if err != nil || port < 1 || port > 65535 {
		return c, fmt.Errorf("invalid DATABASE_PORT")
	}
	c.Database.Port = uint16(port)
	switch c.Database.SSLMode {
	case "disable", "allow", "prefer", "require", "verify-ca", "verify-full":
	default:
		return c, fmt.Errorf("invalid DATABASE_SSLMODE")
	}
	c.Database.ConnectTimeout = 5 * time.Second
	c.Database.MaxConns = 10
	c.Database.MinConns = 1
	if value := os.Getenv("DATABASE_MAX_CONNS"); value != "" {
		n, parseErr := strconv.Atoi(value)
		if parseErr != nil || n < 1 || n > 1000 {
			return c, fmt.Errorf("invalid DATABASE_MAX_CONNS")
		}
		c.Database.MaxConns = int32(n)
	}
	if value := os.Getenv("DATABASE_MIN_CONNS"); value != "" {
		n, parseErr := strconv.Atoi(value)
		if parseErr != nil || n < 0 || int32(n) > c.Database.MaxConns {
			return c, fmt.Errorf("invalid DATABASE_MIN_CONNS")
		}
		c.Database.MinConns = int32(n)
	}

	rawReferralKey, err := envValueOrFile("STAFF_REFERRAL_HMAC_KEY", "STAFF_REFERRAL_HMAC_KEY_FILE")
	if err != nil {
		return c, fmt.Errorf("load STAFF_REFERRAL_HMAC_KEY: %w", err)
	}
	if rawReferralKey == "" {
		return c, fmt.Errorf("STAFF_REFERRAL_HMAC_KEY or STAFF_REFERRAL_HMAC_KEY_FILE is required for referral token storage")
	}
	decoded, decodeErr := base64.StdEncoding.DecodeString(rawReferralKey)
	if decodeErr != nil {
		decoded, decodeErr = base64.RawStdEncoding.DecodeString(rawReferralKey)
	}
	if decodeErr != nil || len(decoded) != 32 {
		return c, fmt.Errorf("STAFF_REFERRAL_HMAC_KEY must be base64-encoded 32 bytes")
	}
	c.ReferralHMACKey = decoded

	keyPath := strings.TrimSpace(os.Getenv("PLATFORM_CONTEXT_HMAC_KEY_FILE"))
	if keyPath == "" {
		return c, fmt.Errorf("PLATFORM_CONTEXT_HMAC_KEY_FILE is required")
	}
	c.Database.RLSContextKey, err = rlscontext.LoadKeyFile(keyPath)
	if err != nil {
		return c, fmt.Errorf("load Platform RLS context key: %w", err)
	}
	keyIDPath := strings.TrimSpace(os.Getenv("PLATFORM_CONTEXT_KEY_ID_FILE"))
	if keyIDPath == "" {
		return c, fmt.Errorf("PLATFORM_CONTEXT_KEY_ID_FILE is required")
	}
	keyID, err := readProtectedKeyID(keyIDPath)
	if err != nil {
		return c, err
	}
	c.Database.RLSContextKeyID = keyID
	return c, nil
}

func readProtectedKeyID(path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", fmt.Errorf("inspect Platform RLS key ID file: %w", err)
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("Platform RLS key ID path must be a regular non-symlink file")
	}
	if info.Mode().Perm()&0027 != 0 {
		return "", fmt.Errorf("Platform RLS key ID file permissions are too broad")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read Platform RLS key ID file: %w", err)
	}
	value := strings.TrimSpace(string(raw))
	if !contextKeyIDPattern.MatchString(value) {
		return "", fmt.Errorf("Platform RLS key ID file must contain 16 lowercase hexadecimal characters")
	}
	if _, err := hex.DecodeString(value); err != nil {
		return "", fmt.Errorf("Platform RLS key ID file contains invalid hexadecimal data")
	}
	return value, nil
}

func envValueOrFile(envName, fileEnvName string) (string, error) {
	path := strings.TrimSpace(os.Getenv(fileEnvName))
	if path == "" {
		return os.Getenv(envName), nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("%s: cannot read secret file: %w", fileEnvName, err)
	}
	value := strings.TrimSpace(string(raw))
	if value == "" {
		return "", fmt.Errorf("%s points to an empty file", fileEnvName)
	}
	return value, nil
}

func env(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}


func parseBootstrapAdminConfig(rawEmail, password string) (string, string, error) {
	email := strings.ToLower(strings.TrimSpace(rawEmail))
	if email == "" && password == "" {
		return "", "", nil
	}
	if email == "" || password == "" {
		return "", "", fmt.Errorf("BOOTSTRAP_ADMIN_EMAIL and BOOTSTRAP_ADMIN_PASSWORD must be set together")
	}
	if len(password) < 8 || len(password) > 1024 || strings.TrimSpace(password) == "" {
		return "", "", fmt.Errorf("BOOTSTRAP_ADMIN_PASSWORD must contain 8–1024 non-whitespace bytes")
	}
	address, err := mail.ParseAddress(email)
	if err != nil || address.Address != email || len(email) > 254 {
		return "", "", fmt.Errorf("BOOTSTRAP_ADMIN_EMAIL must be a valid email address")
	}
	return email, password, nil
}
