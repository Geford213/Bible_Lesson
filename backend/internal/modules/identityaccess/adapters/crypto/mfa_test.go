package cryptoadapter

import (
	"bytes"
	"testing"
)

func TestMFASecretCipherRoundTripAndKeyIsolation(t *testing.T) {
	key := bytes.Repeat([]byte{0x41}, 32)
	cipher, err := NewMFASecretCipher(key)
	if err != nil {
		t.Fatalf("NewMFASecretCipher() error = %v", err)
	}

	secret := []byte("JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP")
	encrypted, err := cipher.EncryptSecret(secret)
	if err != nil {
		t.Fatalf("EncryptSecret() error = %v", err)
	}
	if bytes.Contains(encrypted, secret) {
		t.Fatal("ciphertext unexpectedly contains plaintext TOTP secret")
	}
	decrypted, err := cipher.DecryptSecret(encrypted)
	if err != nil {
		t.Fatalf("DecryptSecret() error = %v", err)
	}
	if !bytes.Equal(decrypted, secret) {
		t.Fatal("decrypted TOTP secret does not match original")
	}

	otherKey := bytes.Repeat([]byte{0x42}, 32)
	otherCipher, err := NewMFASecretCipher(otherKey)
	if err != nil {
		t.Fatalf("NewMFASecretCipher(other key) error = %v", err)
	}
	if _, err := otherCipher.DecryptSecret(encrypted); err == nil {
		t.Fatal("ciphertext encrypted with another key must not decrypt")
	}
}

func TestMFASecretCipherRejectsInvalidKeyAndCiphertext(t *testing.T) {
	if _, err := NewMFASecretCipher([]byte("short")); err == nil {
		t.Fatal("constructor must reject a non-32-byte key")
	}
	cipher, err := NewMFASecretCipher(bytes.Repeat([]byte{1}, 32))
	if err != nil {
		t.Fatalf("NewMFASecretCipher() error = %v", err)
	}
	if _, err := cipher.DecryptSecret([]byte("short")); err == nil {
		t.Fatal("DecryptSecret() must reject truncated ciphertext")
	}
}
