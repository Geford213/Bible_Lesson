package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Quantum103/Tele_arch/shared/pkg/rlscontext"
)

func (s *StaffAuthService) ConfigureActorContextSigningKey(key []byte, keyID string) error {
	if s == nil || len(key) != rlscontext.KeySize || strings.TrimSpace(keyID) == "" {
		return errors.New("Auth actor RLS signing key and key ID are required")
	}
	s.actorContextKey = append([]byte(nil), key...)
	s.actorContextKeyID = strings.TrimSpace(keyID)
	return nil
}

// SignActorRLSContext signs an actor context only after independently
// authenticating the staff session and re-reading the authoritative Auth
// authorization snapshot. User-supplied actor IDs/revisions are expectations,
// never the source of identity or authorization.
func (s *StaffAuthService) SignActorRLSContext(
	ctx context.Context,
	sessionToken string,
	expectedStaffID, expectedRevision int64,
	transactionID int64,
	backendPID int32,
	nonce, requestID, correlationID string,
) (string, error) {
	if s == nil || len(s.actorContextKey) != rlscontext.KeySize || s.actorContextKeyID == "" {
		return "", errors.New("Auth actor RLS signer is not configured")
	}
	if expectedStaffID <= 0 || expectedRevision <= 0 || transactionID <= 0 || backendPID <= 0 ||
		strings.TrimSpace(sessionToken) == "" || len(sessionToken) > 128 ||
		strings.TrimSpace(nonce) == "" || len(nonce) > 128 ||
		strings.TrimSpace(requestID) == "" || len(requestID) > 128 ||
		strings.TrimSpace(correlationID) == "" || len(correlationID) > 128 {
		return "", errors.New("invalid Auth actor RLS signing request")
	}

	identity, err := s.AuthenticateSession(ctx, sessionToken)
	if err != nil {
		return "", err
	}
	now := s.now().UTC()
	if identity.StaffID != expectedStaffID ||
		!identity.MFAAuthenticated ||
		identity.MustChangePassword ||
		identity.ExpiresAt.IsZero() ||
		!identity.ExpiresAt.After(now) {
		return "", ErrInvalidStaffSession
	}

	snapshot, err := s.GetStaffAuthorizationSnapshot(ctx, identity.StaffID)
	if err != nil {
		return "", err
	}
	if snapshot.StaffID != identity.StaffID ||
		snapshot.AccountStatus != "active" ||
		snapshot.AuthorizationRevision != expectedRevision ||
		!hasRLSActorRole(snapshot.Roles) {
		return "", ErrInvalidStaffSession
	}

	return rlscontext.Sign(rlscontext.Claims{
		KeyID: s.actorContextKeyID,
		Issuer: "auth",
		Caller: "auth-service",
		Audience: "user",
		Schema: "user",
		Resource: "user_data",
		Action: "access",
		Type: rlscontext.ActorContext,
		ActorStaffID: formatStaffID(identity.StaffID),
		AuthorizationRevision: snapshot.AuthorizationRevision,
		RequestID: requestID,
		CorrelationID: correlationID,
		TransactionID: transactionID,
		BackendPID: backendPID,
		Nonce: nonce,
		IssuedAt: now,
		ExpiresAt: now.Add(60 * time.Second),
	}, s.actorContextKey)
}

func hasRLSActorRole(roles []string) bool {
	for _, role := range roles {
		if role == "administrator" || role == "curator" {
			return true
		}
	}
	return false
}

func formatStaffID(staffID int64) string {
	return fmt.Sprintf("%d", staffID)
}
