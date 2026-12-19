package config

import (
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"
)

func stringValue(lookup func(string) (string, bool), key, fallback string) string {
	value, ok := lookup(key)
	if !ok {
		return fallback
	}
	return value
}

func durationValue(lookup func(string) (string, bool), key string, fallback time.Duration) (time.Duration, error) {
	value := strings.TrimSpace(stringValue(lookup, key, ""))
	if value == "" {
		return fallback, nil
	}

	duration, err := time.ParseDuration(value)
	if err != nil || duration <= 0 {
		return 0, fmt.Errorf("%s must be a positive duration such as 5s or 1m", key)
	}
	return duration, nil
}

func cidrListValue(lookup func(string) (string, bool), key string) ([]*net.IPNet, error) {
	value := strings.TrimSpace(stringValue(lookup, key, ""))
	if value == "" {
		return nil, nil
	}

	entries := strings.Split(value, ",")
	networks := make([]*net.IPNet, 0, len(entries))
	for _, entry := range entries {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			return nil, fmt.Errorf("%s must be a comma-separated list of valid proxy CIDRs", key)
		}
		_, network, err := net.ParseCIDR(entry)
		if err != nil {
			return nil, fmt.Errorf("%s contains an invalid CIDR %q", key, entry)
		}
		prefix, bits := network.Mask.Size()
		if prefix != bits {
			return nil, fmt.Errorf("%s entries must identify individual proxy addresses with /32 or /128 masks", key)
		}
		networks = append(networks, network)
	}
	return networks, nil
}

func intValue(lookup func(string) (string, bool), key string, fallback int) (int, error) {
	value := strings.TrimSpace(stringValue(lookup, key, ""))
	if value == "" {
		return fallback, nil
	}

	parsed, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("%s must be an integer", key)
	}
	return parsed, nil
}

func validateListenAddress(address string) error {
	if strings.TrimSpace(address) != address || address == "" {
		return fmt.Errorf("must be a valid host:port address")
	}
	_, port, err := net.SplitHostPort(address)
	if err != nil || port == "" {
		return fmt.Errorf("must be a valid host:port address, for example :8080")
	}
	portNumber, err := strconv.Atoi(port)
	if err != nil || portNumber < 1 || portNumber > 65535 {
		return fmt.Errorf("port must be between 1 and 65535")
	}
	return nil
}
