package config

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"
)

type Config struct {
	HTTPAddr          string
	InternalToken     string
	AuthServiceURL    string
	UserServiceURL    string
	LessonsURL        string
	ImportDOCXURL     string
	TrustedProxyCIDRs []*net.IPNet
}

func Load() (Config, error) {
	cfg := Config{
		HTTPAddr:       env("GATEWAY_HTTP_ADDR", ":8080"),
		InternalToken:  strings.TrimSpace(os.Getenv("INTERNAL_SERVICE_TOKEN")),
		AuthServiceURL: env("AUTH_SERVICE_URL", "http://auth-service:8081"),
		UserServiceURL: env("USER_SERVICE_URL", "http://user-service:8082"),
		LessonsURL:     env("LESSONS_SERVICE_URL", "http://lessons:8083"),
		ImportDOCXURL:  env("IMPORTDOCX_SERVICE_URL", "http://importdocx:8084"),
	}
	if cfg.InternalToken == "" {
		return Config{}, fmt.Errorf("INTERNAL_SERVICE_TOKEN is required")
	}
	for name, raw := range map[string]string{
		"AUTH_SERVICE_URL":      cfg.AuthServiceURL,
		"USER_SERVICE_URL":      cfg.UserServiceURL,
		"LESSONS_SERVICE_URL":   cfg.LessonsURL,
		"IMPORTDOCX_SERVICE_URL": cfg.ImportDOCXURL,
	} {
		u, err := url.Parse(raw)
		if err != nil || u.Scheme == "" || u.Host == "" ||
			(u.Scheme != "http" && u.Scheme != "https") || u.User != nil ||
			u.RawQuery != "" || u.Fragment != "" {
			return Config{}, fmt.Errorf("%s must be an absolute http(s) URL without credentials, query or fragment", name)
		}
	}
	if raw := strings.TrimSpace(os.Getenv("TRUSTED_PROXY_CIDRS")); raw != "" {
		for _, value := range strings.Split(raw, ",") {
			value = strings.TrimSpace(value)
			_, network, err := net.ParseCIDR(value)
			if err != nil {
				return Config{}, fmt.Errorf("TRUSTED_PROXY_CIDRS contains invalid CIDR %q: %w", value, err)
			}
			cfg.TrustedProxyCIDRs = append(cfg.TrustedProxyCIDRs, network)
		}
	}
	return cfg, nil
}

func env(key, fallback string) string {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	return value
}
