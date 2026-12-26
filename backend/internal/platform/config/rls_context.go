package config

import (
	"encoding/hex"
	"fmt"
	"strings"
)

// RLSContextConfig contains the application-side HMAC signing material used
// to issue transaction-bound RLS contexts. The database stores a separate
// verification copy; this key must never be logged or exposed to requests.
type RLSContextConfig struct {
	KeyID      string
	SigningKey []byte
}

func loadRLSContextConfig(lookup func(string) (string, bool), cfg *Config) error {
	keyID := strings.TrimSpace(stringValue(lookup, "RLS_CONTEXT_KEY_ID", ""))
	if !validRLSContextKeyID(keyID) {
		return fmt.Errorf("RLS_CONTEXT_KEY_ID must contain 1-64 ASCII letters, digits, dots, underscores or hyphens")
	}

	keyHex := strings.TrimSpace(stringValue(lookup, "RLS_CONTEXT_SIGNING_KEY_HEX", ""))
	if keyHex == "" || len(keyHex)%2 != 0 {
		return fmt.Errorf("RLS_CONTEXT_SIGNING_KEY_HEX must be valid hexadecimal encoding of at least 32 bytes")
	}
	key, err := hex.DecodeString(keyHex)
	if err != nil || len(key) < 32 {
		return fmt.Errorf("RLS_CONTEXT_SIGNING_KEY_HEX must be valid hexadecimal encoding of at least 32 bytes")
	}

	cfg.RLSContext = RLSContextConfig{
		KeyID:      keyID,
		SigningKey: append([]byte(nil), key...),
	}
	return nil
}

func validRLSContextKeyID(keyID string) bool {
	if keyID == "" || len(keyID) > 64 {
		return false
	}
	for _, char := range keyID {
		if !(char >= 'a' && char <= 'z') &&
			!(char >= 'A' && char <= 'Z') &&
			!(char >= '0' && char <= '9') &&
			char != '.' && char != '_' && char != '-' {
			return false
		}
	}
	return true
}
