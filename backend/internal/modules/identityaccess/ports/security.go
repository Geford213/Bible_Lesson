package ports

import (
	"context"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
)

// Clock makes time-dependent authentication policies deterministic in tests.
type Clock interface {
	Now() time.Time
}

// PasswordHasher encapsulates the selected password hashing algorithm and its
// work factor. Callers must never persist or log plaintext passwords.
type PasswordHasher interface {
	HashPassword(string) (string, error)
	VerifyPassword(password, encodedHash string) (bool, error)
}

// OpaqueTokenManager generates high-entropy tokens and returns/stores only
// cryptographic digests. Hashing is deliberately kept behind this port so
// business code does not depend on a legacy security package.
type OpaqueTokenManager interface {
	NewToken() (string, [32]byte, error)
	HashToken(string) [32]byte
}

// MFASecretCipher protects TOTP seeds at rest with the configured encryption
// key. It must not expose key material to Domain or Application.
type MFASecretCipher interface {
	EncryptSecret([]byte) ([]byte, error)
	DecryptSecret([]byte) ([]byte, error)
}

// TrustedDeviceTokenManager issues and validates browser-bound trusted-device
// cookies. Password authentication remains mandatory when a token is present.
type TrustedDeviceTokenManager interface {
	Issue(domain.StaffID, int64, string) (string, time.Time, error)
	Validate(token string, staffID domain.StaffID, authVersion int64, userAgent string) bool
}

// TelegramWebAppVerifier validates Telegram's signed initData. It returns
// only fields covered by the HMAC and a digest used for replay prevention.
type TelegramWebAppVerifier interface {
	Verify(context.Context, string) (domain.VerifiedTelegramInitData, error)
}
