package service

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Quantum103/Tele_arch/auth-service/internal/domain"
)

type fakeActorContextStore struct {
	*fakeStaffAuthStore
	snapshot domain.StaffAuthorizationSnapshot
	snapshotErr error
}

func (s *fakeActorContextStore) GetStaffAuthorizationSnapshot(_ context.Context, _ int64) (domain.StaffAuthorizationSnapshot, error) {
	return s.snapshot, s.snapshotErr
}

func (s *fakeActorContextStore) ListStaffRoles(context.Context) ([]domain.StaffRoleDefinition, error) {
	return nil, nil
}

func (s *fakeActorContextStore) GrantStaffRole(context.Context, int64, int64, string, string, int64) (int64, error) {
	return 0, nil
}

func (s *fakeActorContextStore) RevokeStaffRole(context.Context, int64, int64, string, string, int64) (int64, error) {
	return 0, nil
}

func validActorContextFixture() (*StaffAuthService, *fakeActorContextStore) {
	now := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	store := &fakeActorContextStore{
		fakeStaffAuthStore: &fakeStaffAuthStore{
			lookupIdentity: domain.StaffSessionIdentity{
				StaffID: 42,
				Email: "curator@example.test",
				Roles: []string{"curator"},
				AuthorizationRevision: 7,
				ExpiresAt: now.Add(time.Hour),
				LastSeenAt: now.Add(-time.Minute),
				MFAAuthenticated: true,
			},
		},
		snapshot: domain.StaffAuthorizationSnapshot{
			StaffID: 42,
			AccountStatus: "active",
			AuthorizationRevision: 7,
			Roles: []string{"curator"},
		},
	}
	service := NewStaffAuthService(store)
	service.now = func() time.Time { return now }
	if err := service.ConfigureActorContextSigningKey(make([]byte, 32), "1122334455667788"); err != nil {
		panic(err)
	}
	return service, store
}

func TestSignActorRLSContextRequiresValidatedActiveCurrentStaff(t *testing.T) {
	tests := []struct {
		name string
		mutate func(*fakeActorContextStore)
		wantErr error
	}{
		{
			name: "session belongs to a different staff member",
			mutate: func(store *fakeActorContextStore) { store.lookupIdentity.StaffID = 43 },
			wantErr: ErrInvalidStaffSession,
		},
		{
			name: "MFA not verified",
			mutate: func(store *fakeActorContextStore) { store.lookupIdentity.MFAAuthenticated = false },
			wantErr: ErrInvalidStaffSession,
		},
		{
			name: "password change required",
			mutate: func(store *fakeActorContextStore) { store.lookupIdentity.MustChangePassword = true },
			wantErr: ErrInvalidStaffSession,
		},
		{
			name: "expired session",
			mutate: func(store *fakeActorContextStore) { store.lookupIdentity.ExpiresAt = time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC) },
			wantErr: ErrInvalidStaffSession,
		},
		{
			name: "inactive account",
			mutate: func(store *fakeActorContextStore) { store.snapshot.AccountStatus = "inactive" },
			wantErr: ErrInvalidStaffSession,
		},
		{
			name: "stale authorization revision",
			mutate: func(store *fakeActorContextStore) { store.snapshot.AuthorizationRevision = 8 },
			wantErr: ErrInvalidStaffSession,
		},
		{
			name: "revoked staff role",
			mutate: func(store *fakeActorContextStore) { store.snapshot.Roles = nil },
			wantErr: ErrInvalidStaffSession,
		},
		{
			name: "authorization snapshot unavailable",
			mutate: func(store *fakeActorContextStore) { store.snapshotErr = errors.New("database unavailable") },
			wantErr: nil,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			service, store := validActorContextFixture()
			test.mutate(store)
			_, err := service.SignActorRLSContext(
				context.Background(),
				strings.Repeat("A", 43),
				42,
				7,
				12345,
				6789,
				"0123456789abcdef0123456789abcdef",
				"request-actor-123",
				"correlation-actor-123",
			)
			if err == nil {
				t.Fatal("actor context signing unexpectedly succeeded")
			}
			if test.wantErr != nil && !errors.Is(err, test.wantErr) {
				t.Fatalf("error = %v, want %v", err, test.wantErr)
			}
		})
	}
}

func TestSignActorRLSContextSignsOnlyAuthIssuerAndCurrentRevision(t *testing.T) {
	service, _ := validActorContextFixture()
	token, err := service.SignActorRLSContext(
		context.Background(),
		strings.Repeat("A", 43),
		42,
		7,
		12345,
		6789,
		"0123456789abcdef0123456789abcdef",
		"request-actor-123",
		"correlation-actor-123",
	)
	if err != nil {
		t.Fatalf("SignActorRLSContext: %v", err)
	}
	parts := strings.Split(token, ".")
	if len(parts) != 2 {
		t.Fatalf("Auth actor token has invalid envelope: %q", token)
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		t.Fatalf("decode Auth actor token: %v", err)
	}
	claims := string(payload)
	if !strings.Contains(claims, "|auth|auth-service|user|user|user_data|access|actor|") ||
		!strings.Contains(claims, "|42|7|") {
		t.Fatalf("Auth actor token contains unexpected claims: %q", claims)
	}
}
