package service

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"strings"
	"time"
)

const (
	staffTrustedDeviceTTL         = 72 * time.Hour
	staffTrustedDevicePayloadSize = 73
	staffTrustedDeviceTokenSize   = staffTrustedDevicePayloadSize + sha256.Size
	staffTrustedDeviceVersion     = byte(1)
)

// issueTrustedDeviceToken returns an opaque HMAC-authenticated cookie value.
// The signed payload is bound to the account, auth_version and normalized
// browser user-agent. The random nonce prevents identical tokens being issued.
func (s *StaffAuthService) issueTrustedDeviceToken(
	staffID, authVersion int64,
	userAgent string,
) (string, time.Time, error) {
	if staffID <= 0 || authVersion <= 0 || len(s.mfaEncryptionKey) != 32 {
		return "", time.Time{}, errInvalidMFAStore
	}
	userAgent = normalizeTrustedDeviceUserAgent(userAgent)
	if userAgent == "" {
		// MFA remains successful for clients that omit a user-agent, but they
		// will not receive a reusable-device cookie.
		return "", time.Time{}, nil
	}

	now := s.now().UTC().Truncate(time.Second)
	expiresAt := now.Add(staffTrustedDeviceTTL)
	payload := make([]byte, staffTrustedDevicePayloadSize)
	payload[0] = staffTrustedDeviceVersion
	binary.BigEndian.PutUint64(payload[1:9], uint64(staffID))
	binary.BigEndian.PutUint64(payload[9:17], uint64(authVersion))
	binary.BigEndian.PutUint64(payload[17:25], uint64(expiresAt.Unix()))
	userAgentHash := sha256.Sum256([]byte(userAgent))
	copy(payload[25:57], userAgentHash[:])
	if _, err := rand.Read(payload[57:73]); err != nil {
		return "", time.Time{}, err
	}

	mac := s.trustedDeviceMAC(payload)
	tokenBytes := append(payload, mac...)
	return base64.RawURLEncoding.EncodeToString(tokenBytes), expiresAt, nil
}

func (s *StaffAuthService) validTrustedDeviceToken(
	token string,
	staffID, authVersion int64,
	userAgent string,
) bool {
	if len(s.mfaEncryptionKey) != 32 || token == "" || len(token) > 256 ||
		staffID <= 0 || authVersion <= 0 {
		return false
	}
	userAgent = normalizeTrustedDeviceUserAgent(userAgent)
	if userAgent == "" {
		return false
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != staffTrustedDeviceTokenSize ||
		base64.RawURLEncoding.EncodeToString(raw) != token {
		return false
	}

	payload := raw[:staffTrustedDevicePayloadSize]
	if !hmac.Equal(raw[staffTrustedDevicePayloadSize:], s.trustedDeviceMAC(payload)) {
		return false
	}
	if payload[0] != staffTrustedDeviceVersion ||
		binary.BigEndian.Uint64(payload[1:9]) != uint64(staffID) ||
		binary.BigEndian.Uint64(payload[9:17]) != uint64(authVersion) {
		return false
	}
	expiresAt := time.Unix(int64(binary.BigEndian.Uint64(payload[17:25])), 0)
	if !expiresAt.After(s.now()) {
		return false
	}
	userAgentHash := sha256.Sum256([]byte(userAgent))
	return subtle.ConstantTimeCompare(payload[25:57], userAgentHash[:]) == 1
}

func (s *StaffAuthService) trustedDeviceMAC(payload []byte) []byte {
	mac := hmac.New(sha256.New, s.mfaEncryptionKey)
	_, _ = mac.Write([]byte("staff-mfa-trusted-device-cookie-v1\x00"))
	_, _ = mac.Write(payload)
	return mac.Sum(nil)
}

func normalizeTrustedDeviceUserAgent(value string) string {
	value = strings.TrimSpace(strings.ToValidUTF8(value, ""))
	runes := []rune(value)
	if len(runes) > 512 {
		value = string(runes[:512])
	}
	return value
}
