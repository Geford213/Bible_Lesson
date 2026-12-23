package cryptoadapter

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
)

// MFASecretCipher uses AES-256-GCM and the same versioned associated data as
// the legacy staff MFA implementation, so existing encrypted seeds remain
// readable while all new callers depend only on the module port.
type MFASecretCipher struct {
	key []byte
}

func NewMFASecretCipher(key []byte) (*MFASecretCipher, error) {
	if len(key) != 32 {
		return nil, errors.New("MFA encryption key must contain exactly 32 bytes")
	}
	return &MFASecretCipher{key: append([]byte(nil), key...)}, nil
}

func (c *MFASecretCipher) EncryptSecret(secret []byte) ([]byte, error) {
	if c == nil || len(c.key) != 32 || len(secret) == 0 || len(secret) > 256 {
		return nil, errors.New("invalid MFA secret cipher input")
	}
	block, err := aes.NewCipher(c.key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	ciphertext := gcm.Seal(nil, nonce, secret, []byte("staff-mfa-totp-v1"))
	return append(nonce, ciphertext...), nil
}

func (c *MFASecretCipher) DecryptSecret(ciphertext []byte) ([]byte, error) {
	if c == nil || len(c.key) != 32 {
		return nil, errors.New("MFA secret cipher is unavailable")
	}
	block, err := aes.NewCipher(c.key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(ciphertext) < gcm.NonceSize()+gcm.Overhead()+1 {
		return nil, errors.New("encrypted MFA secret is malformed")
	}
	nonce := ciphertext[:gcm.NonceSize()]
	plaintext, err := gcm.Open(nil, nonce, ciphertext[gcm.NonceSize():], []byte("staff-mfa-totp-v1"))
	if err != nil {
		return nil, errors.New("cannot decrypt MFA secret")
	}
	if len(plaintext) == 0 || len(plaintext) > 256 {
		return nil, errors.New("decrypted MFA secret has invalid length")
	}
	return plaintext, nil
}
