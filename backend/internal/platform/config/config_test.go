package config

import (
	"net"
	"strings"
	"testing"
	"time"
)

func lookupFrom(values map[string]string) func(string) (string, bool) {
	return func(key string) (string, bool) {
		value, ok := values[key]
		return value, ok
	}
}

func validEnvironment() map[string]string {
	return map[string]string{
		"DATABASE_HOST":               "localhost",
		"DATABASE_NAME":               "bible_platform",
		"DATABASE_USER":               "bible_runtime",
		"DATABASE_PASSWORD":           "test-password",
		"DATABASE_SYSTEM_PASSWORD":    "test-system-password",
		"STAFF_DATABASE_PASSWORD":     "test-staff-password",
		"WORKER_DATABASE_PASSWORD":    "test-worker-password",
		"RLS_CONTEXT_KEY_ID":          "test-key-2026",
		"RLS_CONTEXT_SIGNING_KEY_HEX": strings.Repeat("11", 32),
		"REDIS_ADDR":                  "localhost:6379",
		"REDIS_PASSWORD":              "test-redis-password",
	}
}

func TestLoadUsesSafeDefaults(t *testing.T) {
	cfg, err := load(lookupFrom(validEnvironment()))
	if err != nil {
		t.Fatalf("load returned error: %v", err)
	}
	if cfg.HTTPAddr != ":8080" {
		t.Errorf("HTTPAddr = %q, want :8080", cfg.HTTPAddr)
	}
	if len(cfg.TrustedProxyCIDRs) != 0 {
		t.Errorf("TrustedProxyCIDRs = %v, want empty safe default", cfg.TrustedProxyCIDRs)
	}
	if cfg.HTTPReadHeaderTimeout != 5*time.Second {
		t.Errorf("HTTPReadHeaderTimeout = %s, want 5s", cfg.HTTPReadHeaderTimeout)
	}
	if cfg.Database.Port != 5432 || cfg.Database.MaxConns != 10 || cfg.Database.MinConns != 1 {
		t.Errorf("unexpected database defaults: %+v", cfg.Database)
	}
	if cfg.Database.StaffPassword != "test-staff-password" || cfg.Database.WorkerPassword != "test-worker-password" {
		t.Error("staff/worker database credentials were not loaded")
	}
	if cfg.RLSContext.KeyID != "test-key-2026" || len(cfg.RLSContext.SigningKey) != 32 {
		t.Errorf("unexpected RLS context configuration: key ID=%q key bytes=%d", cfg.RLSContext.KeyID, len(cfg.RLSContext.SigningKey))
	}
	if cfg.TelegramBotToken != "" {
		t.Errorf("TelegramBotToken = %q, want empty when not configured", cfg.TelegramBotToken)
	}
	if cfg.NotificationTelegramBotToken != "" {
		t.Errorf("NotificationTelegramBotToken = %q, want empty when not configured", cfg.NotificationTelegramBotToken)
	}
	if cfg.TelegramUpdateWorkers != 4 || cfg.TelegramUpdateQueueCapacity != 16 {
		t.Errorf("unexpected Telegram worker defaults: workers=%d queue=%d",
			cfg.TelegramUpdateWorkers, cfg.TelegramUpdateQueueCapacity)
	}
	if cfg.CuratorReminderFirstAfter != 4*time.Hour ||
		cfg.CuratorReminderSecondAfter != 24*time.Hour ||
		cfg.CuratorEscalationAfter != 48*time.Hour {
		t.Errorf("unexpected curator response wait defaults: first=%s second=%s escalation=%s",
			cfg.CuratorReminderFirstAfter, cfg.CuratorReminderSecondAfter, cfg.CuratorEscalationAfter)
	}
	if cfg.Redis.Addr != "localhost:6379" || cfg.Redis.Password != "test-redis-password" || cfg.Redis.DB != 0 || cfg.Redis.ConnectTimeout != 3*time.Second {
		t.Errorf("unexpected Redis defaults: %+v", cfg.Redis)
	}
}

func TestLoadTrimsOptionalTelegramTokens(t *testing.T) {
	values := validEnvironment()
	values["TELEGRAM_BOT_TOKEN"] = "  primary-token  "
	values["NOTIFICATION_TELEGRAM_BOT_TOKEN"] = " notification-token "

	cfg, err := load(lookupFrom(values))
	if err != nil {
		t.Fatalf("load returned error: %v", err)
	}
	if cfg.TelegramBotToken != "primary-token" || cfg.NotificationTelegramBotToken != "notification-token" {
		t.Fatalf("Telegram tokens were not trimmed")
	}
}

func TestLoadRejectsMissingRequiredValues(t *testing.T) {
	tests := []string{
		"DATABASE_HOST",
		"DATABASE_NAME",
		"DATABASE_USER",
		"DATABASE_PASSWORD",
		"DATABASE_SYSTEM_PASSWORD",
		"STAFF_DATABASE_PASSWORD",
		"WORKER_DATABASE_PASSWORD",
		"RLS_CONTEXT_KEY_ID",
		"RLS_CONTEXT_SIGNING_KEY_HEX",
		"REDIS_PASSWORD",
	}
	for _, key := range tests {
		t.Run(key, func(t *testing.T) {
			values := validEnvironment()
			delete(values, key)
			_, err := load(lookupFrom(values))
			if err == nil || !strings.Contains(err.Error(), key) {
				t.Fatalf("expected an error naming %s, got %v", key, err)
			}
		})
	}
}

func TestLoadRejectsInvalidValues(t *testing.T) {
	tests := []struct {
		name  string
		key   string
		value string
		setup func(map[string]string)
	}{
		{name: "listen address", key: "HTTP_ADDR", value: "not-an-address"},
		{name: "malformed trusted proxy CIDR", key: "TRUSTED_PROXY_CIDRS", value: "not-a-cidr"},
		{name: "catch-all trusted proxy CIDR", key: "TRUSTED_PROXY_CIDRS", value: "0.0.0.0/0"},
		{name: "catch-all trusted IPv6 proxy CIDR", key: "TRUSTED_PROXY_CIDRS", value: "::/0"},
		{name: "broad trusted proxy subnet", key: "TRUSTED_PROXY_CIDRS", value: "172.30.250.0/24"},
		{name: "negative timeout", key: "HTTP_READ_TIMEOUT", value: "-1s"},
		{name: "malformed timeout", key: "HTTP_IDLE_TIMEOUT", value: "soon"},
		{name: "database port", key: "DATABASE_PORT", value: "70000"},
		{name: "max connections", key: "DATABASE_MAX_CONNS", value: "0"},
		{name: "three connections cannot serve four role pools", key: "DATABASE_MAX_CONNS", value: "3"},
		{name: "staff password must be distinct", key: "STAFF_DATABASE_PASSWORD", value: "test-password"},
		{name: "worker password must be distinct", key: "WORKER_DATABASE_PASSWORD", value: "test-staff-password"},
		{name: "system password must be distinct from staff", key: "DATABASE_SYSTEM_PASSWORD", value: "test-staff-password"},
		{name: "malformed RLS key ID", key: "RLS_CONTEXT_KEY_ID", value: "bad key"},
		{name: "empty RLS key ID", key: "RLS_CONTEXT_KEY_ID", value: ""},
		{name: "malformed RLS key hex", key: "RLS_CONTEXT_SIGNING_KEY_HEX", value: "not-hex"},
		{name: "short RLS key", key: "RLS_CONTEXT_SIGNING_KEY_HEX", value: strings.Repeat("11", 31)},
		{name: "runtime role must be least-privilege", key: "DATABASE_USER", value: "bible_app"},
		{name: "system password must be separate", key: "DATABASE_SYSTEM_PASSWORD", value: "test-password"},
		{name: "min connections", key: "DATABASE_MIN_CONNS", value: "11", setup: func(values map[string]string) { values["DATABASE_MAX_CONNS"] = "10" }},
		{name: "ssl mode", key: "DATABASE_SSLMODE", value: "unsafe"},
		{name: "Redis address", key: "REDIS_ADDR", value: "not-an-address"},
		{name: "Redis database", key: "REDIS_DB", value: "16"},
		{name: "Redis timeout", key: "REDIS_CONNECT_TIMEOUT", value: "0s"},
		{name: "zero Telegram workers", key: "TELEGRAM_UPDATE_WORKERS", value: "0"},
		{name: "Telegram workers exceed database pool", key: "TELEGRAM_UPDATE_WORKERS", value: "11"},
		{name: "malformed Telegram workers", key: "TELEGRAM_UPDATE_WORKERS", value: "many"},
		{name: "zero Telegram queue", key: "TELEGRAM_UPDATE_QUEUE_CAPACITY", value: "0"},
		{name: "Telegram queue too large", key: "TELEGRAM_UPDATE_QUEUE_CAPACITY", value: "257"},
		{name: "first reminder must be positive", key: "CURATOR_REMINDER_FIRST_AFTER", value: "0s"},
		{name: "second reminder must follow first", key: "CURATOR_REMINDER_SECOND_AFTER", value: "2h"},
		{name: "escalation must follow second", key: "CURATOR_ESCALATION_AFTER", value: "24h"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			values := validEnvironment()
			values[tt.key] = tt.value
			if tt.setup != nil {
				tt.setup(values)
			}
			if tt.key == "TELEGRAM_UPDATE_WORKERS" && tt.name == "Telegram workers exceed database pool" {
				values["DATABASE_MAX_CONNS"] = "10"
			}
			if tt.key == "CURATOR_REMINDER_SECOND_AFTER" {
				values["CURATOR_REMINDER_FIRST_AFTER"] = "4h"
			}
			if tt.key == "CURATOR_ESCALATION_AFTER" {
				values["CURATOR_REMINDER_SECOND_AFTER"] = "24h"
			}
			_, err := load(lookupFrom(values))
			if err == nil {
				t.Fatalf("expected invalid %s to be rejected", tt.key)
			}
		})
	}
}

func TestLoadAcceptsOverrides(t *testing.T) {
	values := validEnvironment()
	values["HTTP_ADDR"] = "127.0.0.1:9090"
	values["HTTP_READ_TIMEOUT"] = "20s"
	values["DATABASE_PORT"] = "5544"
	values["DATABASE_MIN_CONNS"] = "0"
	values["TELEGRAM_UPDATE_WORKERS"] = "3"
	values["TELEGRAM_UPDATE_QUEUE_CAPACITY"] = "24"
	cfg, err := load(lookupFrom(values))
	if err != nil {
		t.Fatalf("load returned error: %v", err)
	}
	if cfg.HTTPAddr != "127.0.0.1:9090" || cfg.HTTPReadTimeout != 20*time.Second || cfg.Database.Port != 5544 || cfg.Database.MinConns != 0 {
		t.Fatalf("unexpected overridden config: %+v", cfg)
	}
	if cfg.TelegramUpdateWorkers != 3 || cfg.TelegramUpdateQueueCapacity != 24 {
		t.Fatalf("unexpected Telegram worker overrides: workers=%d queue=%d",
			cfg.TelegramUpdateWorkers, cfg.TelegramUpdateQueueCapacity)
	}
}

func TestLoadDerivesTelegramWorkerDefaultFromDatabasePool(t *testing.T) {
	tests := []struct {
		name       string
		maxConns   string
		wantWorker int
	}{
		{name: "minimum four-pool budget", maxConns: "4", wantWorker: 2},
		{name: "small four-pool budget", maxConns: "6", wantWorker: 3},
		{name: "standard four-pool budget", maxConns: "10", wantWorker: 4},
		{name: "large pool remains capped", maxConns: "100", wantWorker: 4},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			values := validEnvironment()
			values["DATABASE_MAX_CONNS"] = test.maxConns
			values["DATABASE_MIN_CONNS"] = "0"
			cfg, err := load(lookupFrom(values))
			if err != nil {
				t.Fatalf("load returned error: %v", err)
			}
			if cfg.TelegramUpdateWorkers != test.wantWorker {
				t.Fatalf("TelegramUpdateWorkers = %d, want %d", cfg.TelegramUpdateWorkers, test.wantWorker)
			}
		})
	}
}

func TestLoadParsesTrustedProxyCIDRs(t *testing.T) {
	values := validEnvironment()
	values["TRUSTED_PROXY_CIDRS"] = "192.0.2.10/32, 2001:db8::10/128"

	cfg, err := load(lookupFrom(values))
	if err != nil {
		t.Fatalf("load returned error: %v", err)
	}
	if len(cfg.TrustedProxyCIDRs) != 2 {
		t.Fatalf("TrustedProxyCIDRs count = %d, want 2", len(cfg.TrustedProxyCIDRs))
	}
	if !cfg.TrustedProxyCIDRs[0].Contains(net.ParseIP("192.0.2.10")) ||
		cfg.TrustedProxyCIDRs[0].Contains(net.ParseIP("192.0.2.11")) {
		t.Fatalf("IPv4 trusted proxy CIDR was not parsed as an exact host range: %v", cfg.TrustedProxyCIDRs[0])
	}
	if !cfg.TrustedProxyCIDRs[1].Contains(net.ParseIP("2001:db8::10")) ||
		cfg.TrustedProxyCIDRs[1].Contains(net.ParseIP("2001:db8::11")) {
		t.Fatalf("IPv6 trusted proxy CIDR was not parsed as an exact host range: %v", cfg.TrustedProxyCIDRs[1])
	}
}

func TestLoadRejectsReusingLearningBotTokenForNotifications(t *testing.T) {
	values := validEnvironment()
	values["TELEGRAM_BOT_TOKEN"] = "same-token"
	values["NOTIFICATION_TELEGRAM_BOT_TOKEN"] = " same-token "
	if _, err := load(lookupFrom(values)); err == nil {
		t.Fatal("same token must not be used by both Telegram bots")
	}
}

func TestLoadErrorsDoNotExposeSecretValues(t *testing.T) {
	values := validEnvironment()
	values["DATABASE_MAX_CONNS"] = "secret-like-invalid-number"
	_, err := load(lookupFrom(values))
	if err == nil {
		t.Fatal("expected invalid database pool setting to be rejected")
	}
	for _, secret := range []string{
		"test-password",
		"test-system-password",
		"test-staff-password",
		"test-worker-password",
		"test-redis-password",
		strings.Repeat("11", 32),
		"secret-like-invalid-number",
	} {
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("configuration error exposed a secret value: %q", secret)
		}
	}
}
