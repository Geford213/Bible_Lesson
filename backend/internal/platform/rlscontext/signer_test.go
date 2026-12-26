package rlscontext

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

var testNow = time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)

func testSigner(t *testing.T, active string, keys map[string][]byte) *Signer {
	t.Helper()
	signer, err := NewSigner(Config{
		ActiveKeyID: active,
		Keys:        keys,
		Now:         func() time.Time { return testNow },
	})
	if err != nil {
		t.Fatalf("NewSigner() error = %v", err)
	}
	return signer
}

func validClaims() Claims {
	return Claims{
		ActorID:       42,
		ActorType:     ActorStudent,
		Scope:         "student:self",
		TransactionID: 987654,
		IssuedAt:      testNow.Add(-time.Second),
		ExpiresAt:     testNow.Add(4 * time.Minute),
	}
}

func key(fill byte) []byte {
	value := make([]byte, minimumKeySize)
	for i := range value {
		value[i] = fill
	}
	return value
}

func TestSignAndVerifyRoundTrip(t *testing.T) {
	signer := testSigner(t, "key-2026-12", map[string][]byte{"key-2026-12": key(0x41)})
	got, err := signer.Sign(validClaims())
	if err != nil {
		t.Fatalf("Sign() error = %v", err)
	}
	if len(got.Signature) != 64 {
		t.Fatalf("signature length = %d, want 64 hex characters", len(got.Signature))
	}

	claims, err := signer.Verify(got)
	if err != nil {
		t.Fatalf("Verify() error = %v", err)
	}
	if claims.ActorID != 42 || claims.ActorType != ActorStudent || claims.Scope != "student:self" || claims.TransactionID != 987654 {
		t.Fatalf("verified claims = %+v, unexpected identity or scope", claims)
	}
	if !claims.IssuedAt.Equal(validClaims().IssuedAt) || !claims.ExpiresAt.Equal(validClaims().ExpiresAt) {
		t.Fatalf("verified timestamps = %s/%s", claims.IssuedAt, claims.ExpiresAt)
	}
}

func TestSignProducesCanonicalWirePayload(t *testing.T) {
	signer := testSigner(t, "active", map[string][]byte{"active": key(0x21)})
	signed, err := signer.Sign(validClaims())
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal([]byte(signed.Payload), &fields); err != nil {
		t.Fatalf("payload is not JSON: %v", err)
	}
	for _, name := range []string{"version", "key_id", "actor_id", "actor_type", "scope", "transaction_id", "issued_at", "expires_at"} {
		if _, ok := fields[name]; !ok {
			t.Errorf("payload does not contain %q", name)
		}
	}
	if strings.Contains(signed.Payload, "signature") {
		t.Fatal("signature must be transported separately from the signed payload")
	}
}

func TestVerifyRejectsTamperedPayloadAndSignature(t *testing.T) {
	signer := testSigner(t, "active", map[string][]byte{"active": key(0x31)})
	signed, err := signer.Sign(validClaims())
	if err != nil {
		t.Fatal(err)
	}

	tamperedPayload := signed
	tamperedPayload.Payload = strings.Replace(tamperedPayload.Payload, `"actor_id":42`, `"actor_id":43`, 1)
	if _, err := signer.Verify(tamperedPayload); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("Verify(tampered payload) error = %v, want ErrInvalidSignature", err)
	}

	tamperedSignature := signed
	tamperedSignature.Signature = "00" + signed.Signature[2:]
	if _, err := signer.Verify(tamperedSignature); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("Verify(tampered signature) error = %v, want ErrInvalidSignature", err)
	}
}

func TestVerifyRejectsExpiredContext(t *testing.T) {
	signer := testSigner(t, "active", map[string][]byte{"active": key(0x32)})
	signed, err := signer.Sign(validClaims())
	if err != nil {
		t.Fatal(err)
	}
	later := testNow.Add(5 * time.Minute)
	signer.now = func() time.Time { return later }
	if _, err := signer.Verify(signed); !errors.Is(err, ErrInvalidContext) {
		t.Fatalf("Verify(expired context) error = %v, want ErrInvalidContext", err)
	}
}

func TestSignRejectsInvalidClaims(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Claims)
	}{
		{name: "zero actor ID", mutate: func(c *Claims) { c.ActorID = 0 }},
		{name: "unsupported actor type", mutate: func(c *Claims) { c.ActorType = "system" }},
		{name: "empty scope", mutate: func(c *Claims) { c.Scope = "" }},
		{name: "scope with whitespace", mutate: func(c *Claims) { c.Scope = "student self" }},
		{name: "scope with control syntax", mutate: func(c *Claims) { c.Scope = "student;drop" }},
		{name: "zero transaction ID", mutate: func(c *Claims) { c.TransactionID = 0 }},
		{name: "missing issuance", mutate: func(c *Claims) { c.IssuedAt = time.Time{} }},
		{name: "expiry before issuance", mutate: func(c *Claims) { c.ExpiresAt = c.IssuedAt }},
		{name: "TTL over five minutes", mutate: func(c *Claims) { c.ExpiresAt = c.IssuedAt.Add(5*time.Minute + time.Nanosecond) }},
		{name: "issued in the future", mutate: func(c *Claims) { c.IssuedAt = testNow.Add(time.Minute) }},
		{name: "already expired", mutate: func(c *Claims) { c.ExpiresAt = testNow }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			signer := testSigner(t, "active", map[string][]byte{"active": key(0x33)})
			claims := validClaims()
			test.mutate(&claims)
			if _, err := signer.Sign(claims); !errors.Is(err, ErrInvalidContext) {
				t.Fatalf("Sign() error = %v, want ErrInvalidContext", err)
			}
		})
	}
}

func TestNewSignerValidatesKeyRing(t *testing.T) {
	tests := []struct {
		name string
		cfg  Config
	}{
		{name: "missing active key", cfg: Config{ActiveKeyID: "missing", Keys: map[string][]byte{"other": key(1)}}},
		{name: "empty key ring", cfg: Config{ActiveKeyID: "active"}},
		{name: "short key", cfg: Config{ActiveKeyID: "active", Keys: map[string][]byte{"active": []byte("too short")}}},
		{name: "invalid key ID", cfg: Config{ActiveKeyID: "bad id", Keys: map[string][]byte{"bad id": key(1)}}},
		{name: "TTL too long", cfg: Config{ActiveKeyID: "active", Keys: map[string][]byte{"active": key(1)}, MaxTTL: 6 * time.Minute}},
		{name: "negative clock skew", cfg: Config{ActiveKeyID: "active", Keys: map[string][]byte{"active": key(1)}, ClockSkew: -time.Second}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := NewSigner(test.cfg); !errors.Is(err, ErrInvalidContext) {
				t.Fatalf("NewSigner() error = %v, want ErrInvalidContext", err)
			}
		})
	}
}

func TestKeyRotationRetainsVerificationForPreviousKey(t *testing.T) {
	oldKey, newKey := key(0x11), key(0x22)
	oldSigner := testSigner(t, "old", map[string][]byte{"old": oldKey})
	oldToken, err := oldSigner.Sign(validClaims())
	if err != nil {
		t.Fatal(err)
	}

	rotatedSigner := testSigner(t, "new", map[string][]byte{"old": oldKey, "new": newKey})
	if _, err := rotatedSigner.Verify(oldToken); err != nil {
		t.Fatalf("Verify(old token after rotation) error = %v", err)
	}
	newToken, err := rotatedSigner.Sign(validClaims())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(newToken.Payload, `"key_id":"new"`) {
		t.Fatalf("new token key ID = %s, want new", newToken.Payload)
	}
	if _, err := oldSigner.Verify(newToken); !errors.Is(err, ErrUnknownKey) {
		t.Fatalf("old signer Verify(new token) error = %v, want ErrUnknownKey", err)
	}
}

func TestVerifyRejectsNonCanonicalAndUnknownFields(t *testing.T) {
	signer := testSigner(t, "active", map[string][]byte{"active": key(0x44)})
	signed, err := signer.Sign(validClaims())
	if err != nil {
		t.Fatal(err)
	}

	nonCanonical := signed
	nonCanonical.Payload = " " + signed.Payload
	if _, err := signer.Verify(nonCanonical); !errors.Is(err, ErrInvalidContext) {
		t.Fatalf("Verify(non-canonical payload) error = %v, want ErrInvalidContext", err)
	}

	unknownField := signed
	unknownField.Payload = strings.Replace(signed.Payload, `"version":1`, `"version":1,"unexpected":true`, 1)
	if _, err := signer.Verify(unknownField); !errors.Is(err, ErrInvalidContext) {
		t.Fatalf("Verify(unknown field) error = %v, want ErrInvalidContext", err)
	}
}

func TestSignerCopiesKeyMaterial(t *testing.T) {
	original := key(0x51)
	signer := testSigner(t, "active", map[string][]byte{"active": original})
	for i := range original {
		original[i] = 0
	}
	if _, err := signer.Sign(validClaims()); err != nil {
		t.Fatalf("Sign() after caller mutates original key = %v", err)
	}
}
