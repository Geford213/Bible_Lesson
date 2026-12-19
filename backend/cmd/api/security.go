package main

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"os"
	"strings"
)

type applicationSecurityKeys struct {
	mfaEncryption []byte
	referralHMAC  []byte
}

func loadApplicationSecurityKeys() (applicationSecurityKeys, error) {
	mfaEncryptionKey, err := readStaffMFAEncryptionKey()
	if err != nil {
		return applicationSecurityKeys{}, err
	}
	staffReferralHMACKey, err := readStaffReferralHMACKey()
	if err != nil {
		return applicationSecurityKeys{}, err
	}
	if bytes.Equal(mfaEncryptionKey, staffReferralHMACKey) {
		return applicationSecurityKeys{}, fmt.Errorf("STAFF_REFERRAL_HMAC_KEY must be independent from STAFF_MFA_ENCRYPTION_KEY")
	}

	return applicationSecurityKeys{
		mfaEncryption: mfaEncryptionKey,
		referralHMAC:  staffReferralHMACKey,
	}, nil
}

// readStaffMFAEncryptionKey loads the independent AES-256 key used to encrypt
// staff TOTP seeds. It is intentionally mandatory: production must fail closed.
func readStaffMFAEncryptionKey() ([]byte, error) {
	encoded := strings.TrimSpace(os.Getenv("STAFF_MFA_ENCRYPTION_KEY"))
	key, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil || len(key) != 32 {
		return nil, fmt.Errorf("STAFF_MFA_ENCRYPTION_KEY must be a base64-encoded 32-byte key (generate one with: openssl rand -base64 32)")
	}
	return key, nil
}

// readStaffReferralHMACKey loads the independent 256-bit key used to HMAC
// legacy Telegram referral codes. The key must remain stable across deployments.
func readStaffReferralHMACKey() ([]byte, error) {
	encoded := strings.TrimSpace(os.Getenv("STAFF_REFERRAL_HMAC_KEY"))
	key, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil || len(key) != 32 {
		return nil, fmt.Errorf("STAFF_REFERRAL_HMAC_KEY must be a base64-encoded 32-byte key (generate one with: openssl rand -base64 32)")
	}
	return key, nil
}
