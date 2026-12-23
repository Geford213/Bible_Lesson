package cryptoadapter

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"strings"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/ports"
)

const (
	trustedDeviceTTL         = 72 * time.Hour
	trustedDevicePayloadSize = 73
	trustedDeviceTokenSize   = trustedDevicePayloadSize + sha256.Size
	trustedDeviceVersion     = byte(1)
)

// TrustedDeviceTokens retains the existing browser-bound HMAC cookie format.
// Tokens are not persisted; the account auth_version invalidates them after
// password, MFA, status or role-sensitive security changes.
type TrustedDeviceTokens struct {
	key   []byte
	clock ports.Clock
}

func NewTrustedDeviceTokens(key []byte, clock ports.Clock) (*TrustedDeviceTokens, error) {
	if len(key) != 32 || clock == nil {
		return nil, domain.ErrInvalidState
	}
	return &TrustedDeviceTokens{key: append([]byte(nil), key...), clock: clock}, nil
}

func (m *TrustedDeviceTokens) Issue(staffID domain.StaffID, authVersion int64, userAgent string) (string, time.Time, error) {
	if m == nil || len(m.key) != 32 || m.clock == nil || !staffID.Valid() || authVersion <= 0 {
		return "", time.Time{}, domain.ErrInvalidState
	}
	userAgent = normalizeTrustedDeviceUserAgent(userAgent)
	if userAgent == "" {
		return "", time.Time{}, nil
	}
	expiresAt := m.clock.Now().UTC().Truncate(time.Second).Add(trustedDeviceTTL)
	payload := make([]byte, trustedDevicePayloadSize)
	payload[0] = trustedDeviceVersion
	binary.BigEndian.PutUint64(payload[1:9], uint64(staffID))
	binary.BigEndian.PutUint64(payload[9:17], uint64(authVersion))
	binary.BigEndian.PutUint64(payload[17:25], uint64(expiresAt.Unix()))
	userAgentHash := sha256.Sum256([]byte(userAgent))
	copy(payload[25:57], userAgentHash[:])
	if _, err := rand.Read(payload[57:73]); err != nil {
		return "", time.Time{}, err
	}
	token := append(payload, m.mac(payload)...)
	return base64.RawURLEncoding.EncodeToString(token), expiresAt, nil
}

func (m *TrustedDeviceTokens) Validate(token string, staffID domain.StaffID, authVersion int64, userAgent string) bool {
	if m == nil || len(m.key) != 32 || m.clock == nil || token == "" || len(token) > 256 ||
		!staffID.Valid() || authVersion <= 0 {
		return false
	}
	userAgent = normalizeTrustedDeviceUserAgent(userAgent)
	if userAgent == "" {
		return false
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != trustedDeviceTokenSize || base64.RawURLEncoding.EncodeToString(raw) != token {
		return false
	}
	payload := raw[:trustedDevicePayloadSize]
	if !hmac.Equal(raw[trustedDevicePayloadSize:], m.mac(payload)) ||
		payload[0] != trustedDeviceVersion ||
		binary.BigEndian.Uint64(payload[1:9]) != uint64(staffID) ||
		binary.BigEndian.Uint64(payload[9:17]) != uint64(authVersion) {
		return false
	}
	expiresAt := time.Unix(int64(binary.BigEndian.Uint64(payload[17:25])), 0)
	if !expiresAt.After(m.clock.Now()) {
		return false
	}
	userAgentHash := sha256.Sum256([]byte(userAgent))
	return subtle.ConstantTimeCompare(payload[25:57], userAgentHash[:]) == 1
}

func (m *TrustedDeviceTokens) mac(payload []byte) []byte {
	mac := hmac.New(sha256.New, m.key)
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
