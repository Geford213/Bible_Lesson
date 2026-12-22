package config

import (
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"
)

// RedisConfig contains Redis connection settings.
type RedisConfig struct {
	Addr           string
	Password       string
	DB             int
	ConnectTimeout time.Duration
}

func loadRedisConfig(lookup func(string) (string, bool), cfg *Config) error {
	cfg.Redis.Addr = strings.TrimSpace(stringValue(lookup, "REDIS_ADDR", "localhost:6379"))
	host, redisPort, redisAddrErr := net.SplitHostPort(cfg.Redis.Addr)
	parsedRedisPort, parsedRedisPortErr := strconv.Atoi(redisPort)
	if redisAddrErr != nil || host == "" || parsedRedisPortErr != nil || parsedRedisPort < 1 || parsedRedisPort > 65535 {
		return fmt.Errorf("REDIS_ADDR must be a valid host:port address")
	}

	cfg.Redis.Password = stringValue(lookup, "REDIS_PASSWORD", "")
	if strings.TrimSpace(cfg.Redis.Password) == "" {
		return fmt.Errorf("REDIS_PASSWORD is required")
	}

	redisDB, err := intValue(lookup, "REDIS_DB", 0)
	if err != nil {
		return err
	}
	if redisDB < 0 || redisDB > 15 {
		return fmt.Errorf("REDIS_DB must be between 0 and 15")
	}
	cfg.Redis.DB = redisDB

	if cfg.Redis.ConnectTimeout, err = durationValue(lookup, "REDIS_CONNECT_TIMEOUT", 3*time.Second); err != nil {
		return err
	}

	return nil
}
