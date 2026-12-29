// Package rlscontext implements the canonical signed RLS context token format.
//
 // The package does not authenticate callers. Callers must obtain identity from
 // Auth/User service contracts, begin a database transaction, read its txid and
 // backend PID, and only then call Sign. The database remains the authority that
 // verifies the token and enforces row policies.
package rlscontext

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"
)

const (
	FormatVersion     = "v1"
	KeySize           = 32
	MaxTokenLifetime  = 5 * time.Minute
	MaxEncodedPayload = 4096
)

type ContextType string

const (
	StudentContext        ContextType = "student"
	ActorContext          ContextType = "actor"
	ServiceContext        ContextType = "service"
	SystemOperationContext ContextType = "system_operation"
)

// Claims uses the same fixed field order as platform.verify_rls_context.
// Empty optional values are encoded as empty fields; values may not contain '|'.
type Claims struct {
	KeyID          string
	Issuer         string
	Caller         string
	Audience       string
	Schema         string
	Resource       string
	Action         string
	Type           ContextType
	SubjectID      string
	ActorStaffID          string
	AuthorizationRevision int64
	RequestID             string
	CorrelationID  string
	TransactionID  int64
	BackendPID     int32
	Nonce          string
	IssuedAt       time.Time
	ExpiresAt      time.Time
}

var (
	keyIDPattern  = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
	identityPattern = regexp.MustCompile(`^[A-Za-z0-9._:-]{0,128}$`)
	callerPattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,62}$`)
	resourcePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)
	actionPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)
	noncePattern  = regexp.MustCompile(`^[A-Za-z0-9_-]{16,128}$`)
)

// Sign creates a token as base64url(payload) + "." + base64url(HMAC-SHA-256).
// It never logs or persists key material. The database verifies transaction and
// backend binding, scope, validity and signature before returning trusted claims.
func Sign(claims Claims, key []byte) (string, error) {
	if len(key) != KeySize {
		return "", fmt.Errorf("RLS HMAC key must contain exactly %d bytes", KeySize)
	}
	payload, err := canonicalPayload(claims)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write(payload)
	signature := mac.Sum(nil)

	return base64.RawURLEncoding.EncodeToString(payload) + "." +
		base64.RawURLEncoding.EncodeToString(signature), nil
}

// NewNonce returns a cryptographically random, URL-safe context nonce.
func NewNonce() (string, error) {
	var raw [24]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("generate RLS context nonce: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw[:]), nil
}

// LoadKeyFile loads a 32-byte key stored as 64 lowercase hexadecimal characters.
// Symlinks, non-regular files, world permissions, and group write/execute bits
// are rejected. A 0440 secret mount is supported.
func LoadKeyFile(path string) ([]byte, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("RLS HMAC key file path is required")
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, fmt.Errorf("inspect RLS HMAC key file: %w", err)
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("RLS HMAC key path must be a regular non-symlink file")
	}
	if info.Mode().Perm()&0027 != 0 {
		return nil, errors.New("RLS HMAC key file permissions are too broad")
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read RLS HMAC key file: %w", err)
	}
	encoded := strings.TrimSpace(string(content))
	if len(encoded) != KeySize*2 {
		return nil, fmt.Errorf("RLS HMAC key file must contain %d hexadecimal characters", KeySize*2)
	}
	key, err := hex.DecodeString(encoded)
	if err != nil || len(key) != KeySize {
		return nil, errors.New("RLS HMAC key file contains invalid hexadecimal material")
	}
	return key, nil
}

func canonicalPayload(claims Claims) ([]byte, error) {
	if claims.KeyID == "" || !keyIDPattern.MatchString(claims.KeyID) {
		return nil, errors.New("RLS context key ID is invalid")
	}
	if claims.Issuer != "auth" && claims.Issuer != "user" &&
		claims.Issuer != "lessons" && claims.Issuer != "platform" {
		return nil, errors.New("RLS context issuer is invalid")
	}
	if !callerPattern.MatchString(claims.Caller) ||
		!callerPattern.MatchString(claims.Audience) {
		return nil, errors.New("RLS context caller or audience is invalid")
	}
	switch claims.Schema {
	case "auth", "user", "lessons", "platform":
	default:
		return nil, errors.New("RLS context schema is invalid")
	}
	if !resourcePattern.MatchString(claims.Resource) || !actionPattern.MatchString(claims.Action) {
		return nil, errors.New("RLS context resource or action is invalid")
	}
	switch claims.Type {
	case StudentContext:
		if claims.Issuer != "user" || claims.SubjectID == "" {
			return nil, errors.New("student context requires the User issuer and a subject ID")
		}
	case ActorContext:
		if claims.Issuer != "auth" || claims.ActorStaffID == "" || claims.AuthorizationRevision <= 0 {
			return nil, errors.New("actor context requires the Auth issuer, actor staff ID, and positive authorization revision")
		}
	case ServiceContext:
		// Service contexts are issued by an authenticated service identity.
	case SystemOperationContext:
		if claims.Issuer != "platform" {
			return nil, errors.New("system-operation context requires the Platform issuer")
		}
	default:
		return nil, errors.New("RLS context type is invalid")
	}
	if claims.AuthorizationRevision < 0 {
		return nil, errors.New("RLS context authorization revision cannot be negative")
	}
	for name, value := range map[string]string{
		"subject ID": claims.SubjectID,
		"actor staff ID": claims.ActorStaffID,
		"request ID": claims.RequestID,
		"correlation ID": claims.CorrelationID,
	} {
		if !identityPattern.MatchString(value) {
			return nil, fmt.Errorf("RLS context %s is invalid", name)
		}
	}
	if claims.TransactionID <= 0 || claims.BackendPID <= 0 {
		return nil, errors.New("RLS context transaction ID and backend PID must be positive")
	}
	if !noncePattern.MatchString(claims.Nonce) {
		return nil, errors.New("RLS context nonce is invalid")
	}
	if claims.IssuedAt.IsZero() || claims.ExpiresAt.IsZero() {
		return nil, errors.New("RLS context issued-at and expiry timestamps are required")
	}
	issued := claims.IssuedAt.Unix()
	expires := claims.ExpiresAt.Unix()
	if issued <= 0 || expires <= issued || time.Duration(expires-issued)*time.Second > MaxTokenLifetime {
		return nil, errors.New("RLS context validity window is invalid")
	}

	authzRevision := ""
	if claims.AuthorizationRevision > 0 {
		authzRevision = fmt.Sprintf("%d", claims.AuthorizationRevision)
	}
	fields := []string{
		FormatVersion,
		claims.KeyID,
		claims.Issuer,
		claims.Caller,
		claims.Audience,
		claims.Schema,
		claims.Resource,
		claims.Action,
		string(claims.Type),
		claims.SubjectID,
		claims.ActorStaffID,
		authzRevision,
		claims.RequestID,
		claims.CorrelationID,
		fmt.Sprintf("%d", claims.TransactionID),
		fmt.Sprintf("%d", claims.BackendPID),
		claims.Nonce,
		fmt.Sprintf("%d", issued),
		fmt.Sprintf("%d", expires),
	}
	payload := strings.Join(fields, "|")
	if len(payload) > MaxEncodedPayload {
		return nil, errors.New("RLS context payload is too large")
	}
	return []byte(payload), nil
}
