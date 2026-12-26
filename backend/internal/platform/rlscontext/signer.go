// Package rlscontext creates and verifies short-lived, transaction-bound RLS
// contexts. The payload is kept as its exact JSON representation because the
// database verifies the HMAC over those exact bytes.
package rlscontext

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

const (
	// CurrentVersion is the signed RLS context wire-format version.
	CurrentVersion = 1

	// DefaultMaxTTL matches the database-side maximum context lifetime.
	DefaultMaxTTL = 5 * time.Minute

	minimumKeySize  = 32
	maximumKeyIDLen = 64
	maximumScopeLen = 128
)

var (
	ErrInvalidContext   = errors.New("invalid RLS context")
	ErrUnknownKey       = errors.New("unknown RLS signing key")
	ErrInvalidSignature = errors.New("invalid RLS context signature")
)

// ActorType identifies the kind of principal represented by a context.
type ActorType string

const (
	ActorStudent ActorType = "student"
	ActorStaff   ActorType = "staff"
	ActorWorker  ActorType = "worker"
)

// Claims are the application-controlled fields of a signed RLS context.
// TransactionID must be obtained from the same PostgreSQL transaction in
// which the context will be installed.
type Claims struct {
	ActorID       int64
	ActorType     ActorType
	Scope         string
	TransactionID int64
	IssuedAt      time.Time
	ExpiresAt     time.Time
}

// SignedContext contains the exact JSON payload and its lowercase hexadecimal
// HMAC-SHA256 signature. Payload must be installed unchanged in the
// transaction-local database setting that the RLS helpers verify.
type SignedContext struct {
	Payload   string
	Signature string
}

// Config configures a signer/verifier key ring. The active key signs new
// contexts; all configured keys remain available to verify contexts signed
// before a rotation.
type Config struct {
	ActiveKeyID string
	Keys        map[string][]byte
	MaxTTL      time.Duration
	ClockSkew   time.Duration
	Now         func() time.Time
}

// Signer signs contexts with the active key and verifies contexts against its
// complete key ring. It is safe for concurrent use after construction.
type Signer struct {
	activeKeyID string
	keys        map[string][]byte
	maxTTL      time.Duration
	clockSkew   time.Duration
	now         func() time.Time
}

type wirePayload struct {
	Version       int       `json:"version"`
	KeyID         string    `json:"key_id"`
	ActorID       int64     `json:"actor_id"`
	ActorType     ActorType `json:"actor_type"`
	Scope         string    `json:"scope"`
	TransactionID int64     `json:"transaction_id"`
	IssuedAt      time.Time `json:"issued_at"`
	ExpiresAt     time.Time `json:"expires_at"`
}

// NewSigner validates and copies the supplied key ring. Keys must contain at
// least 256 bits of random material; callers should load them from a secret
// manager or protected runtime configuration, never from an untrusted request.
func NewSigner(cfg Config) (*Signer, error) {
	if !validKeyID(cfg.ActiveKeyID) {
		return nil, fmt.Errorf("%w: active key ID is invalid", ErrInvalidContext)
	}
	if len(cfg.Keys) == 0 {
		return nil, fmt.Errorf("%w: key ring is empty", ErrInvalidContext)
	}

	keys := make(map[string][]byte, len(cfg.Keys))
	for keyID, key := range cfg.Keys {
		if !validKeyID(keyID) {
			return nil, fmt.Errorf("%w: key ID %q is invalid", ErrInvalidContext, keyID)
		}
		if len(key) < minimumKeySize {
			return nil, fmt.Errorf("%w: key %q must contain at least %d bytes", ErrInvalidContext, keyID, minimumKeySize)
		}
		keys[keyID] = bytes.Clone(key)
	}
	if _, ok := keys[cfg.ActiveKeyID]; !ok {
		return nil, fmt.Errorf("%w: active key %q is not in the key ring", ErrInvalidContext, cfg.ActiveKeyID)
	}

	maxTTL := cfg.MaxTTL
	if maxTTL == 0 {
		maxTTL = DefaultMaxTTL
	}
	if maxTTL <= 0 || maxTTL > DefaultMaxTTL {
		return nil, fmt.Errorf("%w: maximum TTL must be between 0 and %s", ErrInvalidContext, DefaultMaxTTL)
	}

	clockSkew := cfg.ClockSkew
	if clockSkew == 0 {
		clockSkew = 30 * time.Second
	}
	if clockSkew < 0 || clockSkew > time.Minute {
		return nil, fmt.Errorf("%w: clock skew must be between 0 and 1m", ErrInvalidContext)
	}

	now := cfg.Now
	if now == nil {
		now = time.Now
	}

	return &Signer{
		activeKeyID: cfg.ActiveKeyID,
		keys:        keys,
		maxTTL:      maxTTL,
		clockSkew:   clockSkew,
		now:         now,
	}, nil
}

// Sign validates claims, serializes them in a deterministic field order, and
// returns a signature over the exact payload bytes.
func (s *Signer) Sign(claims Claims) (SignedContext, error) {
	if s == nil {
		return SignedContext{}, fmt.Errorf("%w: signer is nil", ErrInvalidContext)
	}

	now := s.now().UTC()
	claims.IssuedAt = claims.IssuedAt.UTC()
	claims.ExpiresAt = claims.ExpiresAt.UTC()
	if err := validateClaims(claims, now, s.maxTTL, s.clockSkew); err != nil {
		return SignedContext{}, err
	}

	payload := wirePayload{
		Version:       CurrentVersion,
		KeyID:         s.activeKeyID,
		ActorID:       claims.ActorID,
		ActorType:     claims.ActorType,
		Scope:         claims.Scope,
		TransactionID: claims.TransactionID,
		IssuedAt:      claims.IssuedAt,
		ExpiresAt:     claims.ExpiresAt,
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return SignedContext{}, fmt.Errorf("encode RLS context: %w", err)
	}

	return SignedContext{
		Payload:   string(encoded),
		Signature: sign(encoded, s.keys[s.activeKeyID]),
	}, nil
}

// Verify checks the payload format, key ID, claims, lifetime, transaction
// binding fields, and HMAC. It returns claims only after signature validation.
func (s *Signer) Verify(signed SignedContext) (Claims, error) {
	if s == nil {
		return Claims{}, fmt.Errorf("%w: signer is nil", ErrInvalidContext)
	}
	if signed.Payload == "" || len(signed.Payload) > 4096 {
		return Claims{}, fmt.Errorf("%w: payload is empty or too large", ErrInvalidContext)
	}
	if len(signed.Signature) != sha256.Size*2 {
		return Claims{}, ErrInvalidSignature
	}

	var payload wirePayload
	decoder := json.NewDecoder(strings.NewReader(signed.Payload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil {
		return Claims{}, fmt.Errorf("%w: decode payload: %v", ErrInvalidContext, err)
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return Claims{}, fmt.Errorf("%w: payload contains trailing data", ErrInvalidContext)
	}
	if payload.Version != CurrentVersion {
		return Claims{}, fmt.Errorf("%w: unsupported version %d", ErrInvalidContext, payload.Version)
	}
	if !validKeyID(payload.KeyID) {
		return Claims{}, fmt.Errorf("%w: key ID is invalid", ErrInvalidContext)
	}

	// Reject alternative JSON encodings (including duplicate keys and
	// whitespace variations) so every producer emits the same signed format.
	canonical, err := json.Marshal(payload)
	if err != nil || !bytes.Equal(canonical, []byte(signed.Payload)) {
		return Claims{}, fmt.Errorf("%w: payload is not canonical JSON", ErrInvalidContext)
	}

	key, ok := s.keys[payload.KeyID]
	if !ok {
		return Claims{}, ErrUnknownKey
	}
	expected, err := hex.DecodeString(signed.Signature)
	if err != nil {
		return Claims{}, ErrInvalidSignature
	}
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(signed.Payload))
	if !hmac.Equal(expected, mac.Sum(nil)) {
		return Claims{}, ErrInvalidSignature
	}

	claims := Claims{
		ActorID:       payload.ActorID,
		ActorType:     payload.ActorType,
		Scope:         payload.Scope,
		TransactionID: payload.TransactionID,
		IssuedAt:      payload.IssuedAt,
		ExpiresAt:     payload.ExpiresAt,
	}
	if err := validateClaims(claims, s.now().UTC(), s.maxTTL, s.clockSkew); err != nil {
		return Claims{}, err
	}
	return claims, nil
}

func validateClaims(claims Claims, now time.Time, maxTTL, clockSkew time.Duration) error {
	if claims.ActorID <= 0 {
		return fmt.Errorf("%w: actor ID must be positive", ErrInvalidContext)
	}
	switch claims.ActorType {
	case ActorStudent, ActorStaff, ActorWorker:
	default:
		return fmt.Errorf("%w: actor type %q is unsupported", ErrInvalidContext, claims.ActorType)
	}
	if !validScope(claims.Scope) {
		return fmt.Errorf("%w: scope is invalid", ErrInvalidContext)
	}
	if claims.TransactionID <= 0 {
		return fmt.Errorf("%w: transaction ID must be positive", ErrInvalidContext)
	}
	if claims.IssuedAt.IsZero() || claims.ExpiresAt.IsZero() {
		return fmt.Errorf("%w: issued-at and expires-at are required", ErrInvalidContext)
	}
	if !claims.ExpiresAt.After(claims.IssuedAt) {
		return fmt.Errorf("%w: expiry must be after issuance", ErrInvalidContext)
	}
	if claims.ExpiresAt.Sub(claims.IssuedAt) > maxTTL {
		return fmt.Errorf("%w: context lifetime exceeds %s", ErrInvalidContext, maxTTL)
	}
	if claims.IssuedAt.After(now.Add(clockSkew)) {
		return fmt.Errorf("%w: context was issued in the future", ErrInvalidContext)
	}
	if !claims.ExpiresAt.After(now) {
		return fmt.Errorf("%w: context has expired", ErrInvalidContext)
	}
	return nil
}

func validKeyID(keyID string) bool {
	if len(keyID) == 0 || len(keyID) > maximumKeyIDLen {
		return false
	}
	for _, r := range keyID {
		if !(r >= 'a' && r <= 'z') && !(r >= 'A' && r <= 'Z') &&
			!(r >= '0' && r <= '9') && r != '-' && r != '_' && r != '.' {
			return false
		}
	}
	return true
}

func validScope(scope string) bool {
	if len(scope) == 0 || len(scope) > maximumScopeLen || strings.TrimSpace(scope) != scope {
		return false
	}
	for _, r := range scope {
		if !(r >= 'a' && r <= 'z') && !(r >= 'A' && r <= 'Z') &&
			!(r >= '0' && r <= '9') && r != '-' && r != '_' && r != '.' && r != ':' {
			return false
		}
	}
	return true
}

func sign(payload, key []byte) string {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write(payload)
	return hex.EncodeToString(mac.Sum(nil))
}
