package config

import (
	"fmt"
	"time"
)

func loadHTTPConfig(lookup func(string) (string, bool), cfg *Config) error {
	cfg.HTTPAddr = stringValue(lookup, "HTTP_ADDR", ":8080")
	if err := validateListenAddress(cfg.HTTPAddr); err != nil {
		return fmt.Errorf("HTTP_ADDR: %w", err)
	}

	var err error
	if cfg.HTTPReadTimeout, err = durationValue(lookup, "HTTP_READ_TIMEOUT", 15*time.Second); err != nil {
		return err
	}
	if cfg.HTTPReadHeaderTimeout, err = durationValue(lookup, "HTTP_READ_HEADER_TIMEOUT", 5*time.Second); err != nil {
		return err
	}
	if cfg.HTTPWriteTimeout, err = durationValue(lookup, "HTTP_WRITE_TIMEOUT", 15*time.Second); err != nil {
		return err
	}
	if cfg.HTTPIdleTimeout, err = durationValue(lookup, "HTTP_IDLE_TIMEOUT", 60*time.Second); err != nil {
		return err
	}
	if cfg.TrustedProxyCIDRs, err = cidrListValue(lookup, "TRUSTED_PROXY_CIDRS"); err != nil {
		return err
	}

	return nil
}
