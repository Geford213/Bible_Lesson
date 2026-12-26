// Package config is a compatibility facade for the legacy import path.
// New code should depend on internal/platform/config.
package config

import platformconfig "github.com/Quantum103/Telegramm-Bot/backend/internal/platform/config"

// Config is an alias to the centralized infrastructure configuration.
type Config = platformconfig.Config

// DatabaseConfig preserves the legacy PostgreSQL configuration type.
type DatabaseConfig = platformconfig.DatabaseConfig

// RLSContextConfig exposes the application-side signed RLS context key config.
type RLSContextConfig = platformconfig.RLSContextConfig

// RedisConfig preserves the legacy Redis configuration type.
type RedisConfig = platformconfig.RedisConfig

// Load delegates configuration loading and validation to Platform Config.
func Load() (Config, error) {
	return platformconfig.Load()
}
