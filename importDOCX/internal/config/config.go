package config

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
)

type Config struct {
	HTTPAddr             string
	InternalServiceToken string
	AuthServiceURL       string
	LessonsServiceURL    string
	RedisAddr            string
	RedisPassword        string
	RedisDB              int
	TrustedProxyCIDRs    []*net.IPNet
}

func Load() (Config, error) {
	cfg := Config{
		HTTPAddr:             env("IMPORTDOCX_HTTP_ADDR", ":8084"),
		InternalServiceToken: strings.TrimSpace(os.Getenv("INTERNAL_SERVICE_TOKEN")),
		AuthServiceURL:       env("AUTH_SERVICE_URL", "http://auth-service:8081"),
		LessonsServiceURL:    env("LESSONS_SERVICE_URL", "http://lessons:8083"),
		RedisAddr:            env("REDIS_ADDR", "redis:6379"),
		RedisPassword:        os.Getenv("REDIS_PASSWORD"),
	}
	if cfg.InternalServiceToken == "" {
		return Config{}, fmt.Errorf("INTERNAL_SERVICE_TOKEN is required")
	}
	if err := validateURL("AUTH_SERVICE_URL", cfg.AuthServiceURL); err != nil {
		return Config{}, err
	}
	if err := validateURL("LESSONS_SERVICE_URL", cfg.LessonsServiceURL); err != nil {
		return Config{}, err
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

func env(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func validateURL(name, raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" ||
		(u.Scheme != "http" && u.Scheme != "https") || u.User != nil ||
		u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("%s must be an absolute http(s) URL without credentials, query or fragment", name)
	}
	return nil
}
