package config

import (
	"fmt"
	"strings"
	"time"
)

// DatabaseConfig contains PostgreSQL connection and pool settings.
type DatabaseConfig struct {
	Host           string
	Port           uint16
	Name           string
	User           string
	Password       string
	SystemPassword string
	StaffPassword  string
	WorkerPassword string
	SSLMode        string
	ConnectTimeout time.Duration
	MaxConns       int32
	MinConns       int32
}

func loadDatabaseConfig(lookup func(string) (string, bool), cfg *Config) error {
	cfg.Database.Host = strings.TrimSpace(stringValue(lookup, "DATABASE_HOST", ""))
	cfg.Database.Name = strings.TrimSpace(stringValue(lookup, "DATABASE_NAME", ""))
	cfg.Database.User = strings.TrimSpace(stringValue(lookup, "DATABASE_USER", ""))
	cfg.Database.Password = stringValue(lookup, "DATABASE_PASSWORD", "")
	cfg.Database.SystemPassword = stringValue(lookup, "DATABASE_SYSTEM_PASSWORD", "")
	cfg.Database.StaffPassword = stringValue(lookup, "STAFF_DATABASE_PASSWORD", "")
	cfg.Database.WorkerPassword = stringValue(lookup, "WORKER_DATABASE_PASSWORD", "")
	if cfg.Database.Host == "" {
		return fmt.Errorf("DATABASE_HOST is required")
	}
	if cfg.Database.Name == "" {
		return fmt.Errorf("DATABASE_NAME is required")
	}
	if cfg.Database.User == "" {
		return fmt.Errorf("DATABASE_USER is required")
	}
	if cfg.Database.User != "bible_runtime" {
		return fmt.Errorf("DATABASE_USER must be bible_runtime; trusted operations use distinct database logins")
	}
	if strings.TrimSpace(cfg.Database.Password) == "" {
		return fmt.Errorf("DATABASE_PASSWORD is required")
	}

	passwords := []struct {
		name  string
		value string
	}{
		{name: "DATABASE_SYSTEM_PASSWORD", value: cfg.Database.SystemPassword},
		{name: "STAFF_DATABASE_PASSWORD", value: cfg.Database.StaffPassword},
		{name: "WORKER_DATABASE_PASSWORD", value: cfg.Database.WorkerPassword},
	}
	seenPasswords := map[string]string{
		cfg.Database.Password: "DATABASE_PASSWORD",
	}
	for _, password := range passwords {
		if strings.TrimSpace(password.value) == "" {
			return fmt.Errorf("%s is required", password.name)
		}
		if previous, exists := seenPasswords[password.value]; exists {
			return fmt.Errorf("%s must differ from %s", password.name, previous)
		}
		seenPasswords[password.value] = password.name
	}

	port, err := intValue(lookup, "DATABASE_PORT", 5432)
	if err != nil {
		return err
	}
	if port < 1 || port > 65535 {
		return fmt.Errorf("DATABASE_PORT must be between 1 and 65535")
	}
	cfg.Database.Port = uint16(port)

	cfg.Database.SSLMode = stringValue(lookup, "DATABASE_SSLMODE", "disable")
	switch cfg.Database.SSLMode {
	case "disable", "allow", "prefer", "require", "verify-ca", "verify-full":
	default:
		return fmt.Errorf("DATABASE_SSLMODE must be one of disable, allow, prefer, require, verify-ca, verify-full")
	}

	if cfg.Database.ConnectTimeout, err = durationValue(lookup, "DATABASE_CONNECT_TIMEOUT", 5*time.Second); err != nil {
		return err
	}

	maxConns, err := intValue(lookup, "DATABASE_MAX_CONNS", 10)
	if err != nil {
		return err
	}
	minConns, err := intValue(lookup, "DATABASE_MIN_CONNS", 1)
	if err != nil {
		return err
	}
	if maxConns < 4 || maxConns > 1000 {
		return fmt.Errorf("DATABASE_MAX_CONNS must be between 4 and 1000 when four isolated database pools are enabled")
	}
	if minConns < 0 || minConns > maxConns {
		return fmt.Errorf("DATABASE_MIN_CONNS must be between 0 and DATABASE_MAX_CONNS")
	}
	cfg.Database.MaxConns = int32(maxConns)
	cfg.Database.MinConns = int32(minConns)

	return nil
}
