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
		return fmt.Errorf("DATABASE_USER must be bible_runtime; trusted operations use the separate bible_system account")
	}
	if strings.TrimSpace(cfg.Database.Password) == "" {
		return fmt.Errorf("DATABASE_PASSWORD is required")
	}
	if strings.TrimSpace(cfg.Database.SystemPassword) == "" {
		return fmt.Errorf("DATABASE_SYSTEM_PASSWORD is required")
	}
	if cfg.Database.SystemPassword == cfg.Database.Password {
		return fmt.Errorf("DATABASE_SYSTEM_PASSWORD must differ from DATABASE_PASSWORD")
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
	if maxConns < 2 || maxConns > 1000 {
		return fmt.Errorf("DATABASE_MAX_CONNS must be between 2 and 1000")
	}
	if minConns < 0 || minConns > maxConns {
		return fmt.Errorf("DATABASE_MIN_CONNS must be between 0 and DATABASE_MAX_CONNS")
	}
	cfg.Database.MaxConns = int32(maxConns)
	cfg.Database.MinConns = int32(minConns)

	return nil
}
