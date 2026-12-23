package cryptoadapter

import (
	"bytes"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
)

type trustedDevicesTestClock struct {
	now time.Time
}

func (c *trustedDevicesTestClock) Now() time.Time {
	return c.now
}

func TestTrustedDeviceTokenIsBoundToAccountVersionAndUserAgent(t *testing.T) {
	clock := &trustedDevicesTestClock{now: time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)}
	manager, err := NewTrustedDeviceTokens(bytes.Repeat([]byte{0x31}, 32), clock)
	if err != nil {
		t.Fatalf("NewTrustedDeviceTokens() error = %v", err)
	}

	token, expiresAt, err := manager.Issue(domain.StaffID(42), 7, "Example Browser/1.0")
	if err != nil {
		t.Fatalf("Issue() error = %v", err)
	}
	if token == "" || !expiresAt.Equal(clock.now.Add(72*time.Hour)) {
		t.Fatalf("Issue() returned invalid token expiry: %q, %s", token, expiresAt)
	}
	if !manager.Validate(token, domain.StaffID(42), 7, " Example Browser/1.0 ") {
		t.Fatal("valid token should accept the same normalized user-agent")
	}
	if manager.Validate(token, domain.StaffID(42), 8, "Example Browser/1.0") {
		t.Fatal("token must be invalid after auth_version changes")
	}
	if manager.Validate(token, domain.StaffID(43), 7, "Example Browser/1.0") {
		t.Fatal("token must be bound to its staff account")
	}
	if manager.Validate(token, domain.StaffID(42), 7, "Another Browser/1.0") {
		t.Fatal("token must be bound to its browser user-agent")
	}

	clock.now = expiresAt
	if manager.Validate(token, domain.StaffID(42), 7, "Example Browser/1.0") {
		t.Fatal("trusted-device token must expire at its expiry time")
	}
}

func TestTrustedDeviceTokenRequiresUserAgentAndValidKey(t *testing.T) {
	clock := &trustedDevicesTestClock{now: time.Now()}
	manager, err := NewTrustedDeviceTokens(bytes.Repeat([]byte{0x51}, 32), clock)
	if err != nil {
		t.Fatalf("NewTrustedDeviceTokens() error = %v", err)
	}
	if token, expiry, err := manager.Issue(domain.StaffID(1), 1, "   "); err != nil || token != "" || !expiry.IsZero() {
		t.Fatalf("empty user-agent should not issue a reusable cookie: token=%q expiry=%s err=%v", token, expiry, err)
	}
	if _, _, err := NewTrustedDeviceTokens([]byte("invalid"), clock); err == nil {
		t.Fatal("constructor must reject a non-32-byte key")
	}
}
