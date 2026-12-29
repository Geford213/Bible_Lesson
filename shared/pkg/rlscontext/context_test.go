package rlscontext

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func testClaims() Claims {
	return Claims{
		KeyID: "key-001",
		Issuer: "user",
		Caller: "user-service",
		Audience: "lessons",
		Schema: "lessons",
		Resource: "student_answers",
		Action: "select",
		Type: StudentContext,
		SubjectID: "student-123",
		RequestID: "req-123",
		CorrelationID: "corr-123",
		TransactionID: 123456789,
		BackendPID: 4321,
		Nonce: "nonce-0123456789ab",
		IssuedAt: time.Unix(1798450000, 0).UTC(),
		ExpiresAt: time.Unix(1798450060, 0).UTC(),
	}
}

func TestSignGoldenVector(t *testing.T) {
	key := make([]byte, KeySize)
	for index := range key {
		key[index] = byte(index)
	}
	token, err := Sign(testClaims(), key)
	if err != nil {
		t.Fatal(err)
	}
	const want = "djF8a2V5LTAwMXx1c2VyfHVzZXItc2VydmljZXxsZXNzb25zfGxlc3NvbnN8c3R1ZGVudF9hbnN3ZXJzfHNlbGVjdHxzdHVkZW50fHN0dWRlbnQtMTIzfHx8cmVxLTEyM3xjb3JyLTEyM3wxMjM0NTY3ODl8NDMyMXxub25jZS0wMTIzNDU2Nzg5YWJ8MTc5ODQ1MDAwMHwxNzk4NDUwMDYw.xWjmS2Ad04fZb6PI4ZXGUoP0bsxrwzg5QB7Hltor0dc"
	if token != want {
		t.Fatalf("canonical token mismatch\n got: %s\nwant: %s", token, want)
	}
}

func TestSignRejectsInvalidClaimsAndKey(t *testing.T) {
	claims := testClaims()
	if _, err := Sign(claims, []byte("short")); err == nil {
		t.Fatal("expected invalid key length to fail")
	}
	claims.Type = SystemOperationContext
	if _, err := Sign(claims, make([]byte, KeySize)); err == nil {
		t.Fatal("expected system context with User issuer to fail")
	}

	claims = testClaims()
	claims.Type = ActorContext
	claims.Issuer = "auth"
	claims.SubjectID = ""
	claims.ActorStaffID = "staff-123"
	if _, err := Sign(claims, make([]byte, KeySize)); err == nil {
		t.Fatal("expected actor context without authorization revision to fail")
	}
	claims.AuthorizationRevision = 42
	if _, err := Sign(claims, make([]byte, KeySize)); err != nil {
		t.Fatalf("valid actor context with authorization revision failed: %v", err)
	}
	claims = testClaims()
	claims.SubjectID = "student|attacker"
	if _, err := Sign(claims, make([]byte, KeySize)); err == nil {
		t.Fatal("expected delimiter injection to fail")
	}
	claims = testClaims()
	claims.ExpiresAt = claims.IssuedAt.Add(MaxTokenLifetime + time.Second)
	if _, err := Sign(claims, make([]byte, KeySize)); err == nil {
		t.Fatal("expected overlong context lifetime to fail")
	}
}

func TestLoadKeyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "context.key")
	want := make([]byte, KeySize)
	for index := range want {
		want[index] = byte(255 - index)
	}
	if err := os.WriteFile(path, []byte(hex.EncodeToString(want)), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := LoadKeyFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Fatal("loaded key did not match")
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadKeyFile(path); err == nil {
		t.Fatal("expected overly broad key permissions to be rejected")
	}
}

func TestNewNonce(t *testing.T) {
	first, err := NewNonce()
	if err != nil {
		t.Fatal(err)
	}
	second, err := NewNonce()
	if err != nil {
		t.Fatal(err)
	}
	if first == second || len(first) < 16 {
		t.Fatal("nonce generator did not produce unique high-entropy values")
	}
}
