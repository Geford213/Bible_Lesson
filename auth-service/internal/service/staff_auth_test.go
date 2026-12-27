package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Quantum103/Tele_arch/auth-service/internal/auth"
	"github.com/Quantum103/Tele_arch/auth-service/internal/domain"
)

type fakeStaffAuthStore struct {
	credentials        domain.StaffCredentials
	getErr             error
	session            domain.StaffSession
	createErr          error
	lookupIdentity     domain.StaffSessionIdentity
	lookupErr          error
	lookupHash         [32]byte
	lookupCalled       bool
	touchErr           error
	touchedHash        [32]byte
	touchedIdle        time.Duration
	touchCalled        bool
	revokeErr          error
	revokedHash        [32]byte
	revoked            bool
	created            bool
	sessionViews       []domain.StaffSessionInfo
	listSessionsErr    error
	listSessionsStaff  int64
	listSessionsHash   [32]byte
	listSessionsIdle   time.Duration
	revokeByIDErr      error
	revokedByIDStaff   int64
	revokedByID        int64
	revokedByIDHash    [32]byte
	revokedByIDCurrent bool
	revokeOthersErr    error
	revokeOthersStaff  int64
	revokeOthersHash   [32]byte
	revokeOthersCount  int64
}

func (s *fakeStaffAuthStore) GetCredentialsByEmail(_ context.Context, _ string) (domain.StaffCredentials, error) {
	return s.credentials, s.getErr
}

func (s *fakeStaffAuthStore) CreateSession(_ context.Context, session domain.StaffSession) error {
	s.created = true
	s.session = session
	return s.createErr
}

func (s *fakeStaffAuthStore) GetActiveSessionByTokenHash(_ context.Context, tokenHash [32]byte) (domain.StaffSessionIdentity, error) {
	s.lookupCalled = true
	s.lookupHash = tokenHash
	return s.lookupIdentity, s.lookupErr
}

func (s *fakeStaffAuthStore) TouchSessionByTokenHash(_ context.Context, tokenHash [32]byte, idle time.Duration) error {
	s.touchCalled = true
	s.touchedHash = tokenHash
	s.touchedIdle = idle
	return s.touchErr
}

func (s *fakeStaffAuthStore) RevokeSessionByTokenHash(_ context.Context, tokenHash [32]byte) error {
	s.revoked = true
	s.revokedHash = tokenHash
	return s.revokeErr
}

func (s *fakeStaffAuthStore) ListActiveSessions(_ context.Context, staffID int64, currentHash [32]byte, idle time.Duration) ([]domain.StaffSessionInfo, error) {
	s.listSessionsStaff, s.listSessionsHash, s.listSessionsIdle = staffID, currentHash, idle
	return s.sessionViews, s.listSessionsErr
}

func (s *fakeStaffAuthStore) RevokeSessionByID(_ context.Context, staffID, sessionID int64, currentHash [32]byte) (bool, error) {
	s.revokedByIDStaff, s.revokedByID, s.revokedByIDHash = staffID, sessionID, currentHash
	return s.revokedByIDCurrent, s.revokeByIDErr
}

func (s *fakeStaffAuthStore) RevokeOtherSessions(_ context.Context, staffID int64, currentHash [32]byte) (int64, error) {
	s.revokeOthersStaff, s.revokeOthersHash = staffID, currentHash
	return s.revokeOthersCount, s.revokeOthersErr
}

func TestStaffLoginFailsClosedWithoutMFAConfiguration(t *testing.T) {
	password := "correct horse battery staple"
	passwordHash, err := auth.HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	store := &fakeStaffAuthStore{credentials: domain.StaffCredentials{
		ID: 42, DisplayName: "Admin", Email: "admin@example.com",
		PasswordHash: passwordHash, AccountStatus: "active",
	}}
	_, err = NewStaffAuthService(store).Login(context.Background(), " ADMIN@example.com ", password)
	if !errors.Is(err, errInvalidMFAStore) {
		t.Fatalf("Login() error = %v, want fail-closed MFA configuration error", err)
	}
	if store.created {
		t.Fatal("password-only login created a session without MFA")
	}
}
func TestStaffLoginRejectsInvalidCredentialsWithoutCreatingSession(t *testing.T) {
	passwordHash, err := auth.HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name     string
		store    *fakeStaffAuthStore
		email    string
		password string
	}{
		{name: "unknown account", store: &fakeStaffAuthStore{getErr: domain.ErrNotFound}, email: "unknown@example.com", password: "correct horse battery staple"},
		{name: "wrong password", store: &fakeStaffAuthStore{credentials: domain.StaffCredentials{ID: 1, Email: "a@example.com", PasswordHash: passwordHash, AccountStatus: "active"}}, email: "a@example.com", password: "wrong password"},
		{name: "inactive account", store: &fakeStaffAuthStore{credentials: domain.StaffCredentials{ID: 1, Email: "a@example.com", PasswordHash: passwordHash, AccountStatus: "inactive"}}, email: "a@example.com", password: "correct horse battery staple"},
		{name: "locked account", store: &fakeStaffAuthStore{credentials: domain.StaffCredentials{ID: 1, Email: "a@example.com", PasswordHash: passwordHash, AccountStatus: "locked"}}, email: "a@example.com", password: "correct horse battery staple"},
		{name: "missing password hash", store: &fakeStaffAuthStore{credentials: domain.StaffCredentials{ID: 1, Email: "a@example.com", AccountStatus: "active"}}, email: "a@example.com", password: "correct horse battery staple"},
		{name: "invalid email", store: &fakeStaffAuthStore{}, email: " ", password: "correct horse battery staple"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := NewStaffAuthService(tt.store).Login(context.Background(), tt.email, tt.password)
			if !errors.Is(err, ErrInvalidStaffCredentials) {
				t.Fatalf("Login() error = %v, want ErrInvalidStaffCredentials", err)
			}
			if tt.store.created {
				t.Fatal("invalid login unexpectedly created a session")
			}
		})
	}
}

func TestStaffLoginPerformsEquivalentPasswordVerificationForUnknownAndInactiveAccounts(t *testing.T) {
	const (
		candidatePassword = "candidate password for login"
		dummyHash         = "dummy-pbkdf2-hash"
		realHash          = "existing-account-pbkdf2-hash"
	)
	tests := []struct {
		name     string
		store    *fakeStaffAuthStore
		wantHash string
	}{
		{
			name:     "unknown account",
			store:    &fakeStaffAuthStore{getErr: domain.ErrNotFound},
			wantHash: dummyHash,
		},
		{
			name: "existing account with wrong password",
			store: &fakeStaffAuthStore{credentials: domain.StaffCredentials{
				ID: 1, Email: "staff@example.test", PasswordHash: realHash, AccountStatus: "active",
			}},
			wantHash: realHash,
		},
		{
			name: "inactive account",
			store: &fakeStaffAuthStore{credentials: domain.StaffCredentials{
				ID: 1, Email: "staff@example.test", PasswordHash: realHash, AccountStatus: "inactive",
			}},
			wantHash: dummyHash,
		},
		{
			name: "locked account",
			store: &fakeStaffAuthStore{credentials: domain.StaffCredentials{
				ID: 1, Email: "staff@example.test", PasswordHash: realHash, AccountStatus: "locked",
			}},
			wantHash: dummyHash,
		},
		{
			name: "active account with missing password hash",
			store: &fakeStaffAuthStore{credentials: domain.StaffCredentials{
				ID: 1, Email: "staff@example.test", AccountStatus: "active",
			}},
			wantHash: dummyHash,
		},
	}
	var firstError string
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := NewStaffAuthService(tt.store)
			service.dummyPasswordHash = dummyHash
			var verifiedHashes []string
			service.passwordVerifier = func(password, encodedHash string) (bool, error) {
				if password != candidatePassword {
					t.Fatalf("password verifier received unexpected candidate %q", password)
				}
				verifiedHashes = append(verifiedHashes, encodedHash)
				return false, nil
			}

			_, err := service.Login(context.Background(), "staff@example.test", candidatePassword)
			if !errors.Is(err, ErrInvalidStaffCredentials) {
				t.Fatalf("Login() error = %v, want generic invalid credentials", err)
			}
			if len(verifiedHashes) != 1 || verifiedHashes[0] != tt.wantHash {
				t.Fatalf("password verification hashes = %v, want exactly [%s]", verifiedHashes, tt.wantHash)
			}
			if tt.store.created {
				t.Fatal("invalid login unexpectedly created a session")
			}
			if firstError == "" {
				firstError = err.Error()
			} else if err.Error() != firstError {
				t.Fatalf("external service error = %q, want the same generic error %q", err, firstError)
			}
		})
	}
}

func TestStaffDummyPasswordHashIsStableAndUsesTheConfiguredPBKDF2Format(t *testing.T) {
	first, err := loadStaffDummyPasswordHash()
	if err != nil {
		t.Fatalf("load dummy staff password hash: %v", err)
	}
	second, err := loadStaffDummyPasswordHash()
	if err != nil {
		t.Fatalf("load dummy staff password hash a second time: %v", err)
	}
	if first == "" || first != second {
		t.Fatal("dummy staff password hash must be initialized once and remain stable for the process")
	}
	valid, err := auth.VerifyPassword("a different candidate password", first)
	if err != nil {
		t.Fatalf("dummy hash is not a supported current password hash: %v", err)
	}
	if valid {
		t.Fatal("unexpected candidate matched the process-local dummy password hash")
	}
}

func TestNewStaffAuthServiceWithMFARejectsInvalidKeysAndStores(t *testing.T) {
	for _, key := range [][]byte{nil, []byte("too short"), make([]byte, 31), make([]byte, 33)} {
		if _, err := NewStaffAuthServiceWithMFA(&fakeStaffAuthStore{}, key); err == nil {
			t.Fatalf("NewStaffAuthServiceWithMFA accepted a %d-byte key", len(key))
		}
	}
}
func TestStaffLogoutRevokesSessionUsingTokenDigest(t *testing.T) {
	store := &fakeStaffAuthStore{}
	svc := NewStaffAuthService(store)
	token := "opaque-session-token"
	if err := svc.Logout(context.Background(), token); err != nil {
		t.Fatalf("Logout() error = %v", err)
	}
	if !store.revoked {
		t.Fatal("Logout() did not request session revocation")
	}
	if store.revokedHash != auth.HashToken(token) {
		t.Fatal("Logout() did not hash the raw token before persistence")
	}
}

func TestStaffLogoutWithoutTokenIsIdempotent(t *testing.T) {
	store := &fakeStaffAuthStore{}
	if err := NewStaffAuthService(store).Logout(context.Background(), ""); err != nil {
		t.Fatalf("Logout(empty token) error = %v, want nil", err)
	}
	if store.revoked {
		t.Fatal("Logout(empty token) unexpectedly queried the session store")
	}
}

func TestStaffLogoutPropagatesPersistenceError(t *testing.T) {
	store := &fakeStaffAuthStore{revokeErr: errors.New("database unavailable")}
	err := NewStaffAuthService(store).Logout(context.Background(), "opaque-session-token")
	if !errors.Is(err, store.revokeErr) {
		t.Fatalf("Logout() error = %v, want persistence error", err)
	}
}

func TestAuthenticateSessionLooksUpTokenDigest(t *testing.T) {
	token := strings.Repeat("A", 43)
	identity := domain.StaffSessionIdentity{
		StaffID: 19, DisplayName: "Curator", Email: "curator@example.test",
		ExpiresAt:        time.Date(2026, 1, 2, 4, 0, 0, 0, time.UTC),
		LastSeenAt:       time.Date(2026, 1, 2, 2, 59, 0, 0, time.UTC),
		MFAAuthenticated: true,
	}
	store := &fakeStaffAuthStore{lookupIdentity: identity}
	svc := NewStaffAuthService(store)
	svc.now = func() time.Time { return time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC) }

	got, err := svc.AuthenticateSession(context.Background(), token)
	if err != nil {
		t.Fatalf("AuthenticateSession() error = %v", err)
	}
	if got.StaffID != identity.StaffID || got.Email != identity.Email {
		t.Fatalf("identity = %+v, want staff ID %d and email %q", got, identity.StaffID, identity.Email)
	}
	if !store.lookupCalled || store.lookupHash != auth.HashToken(token) {
		t.Fatal("AuthenticateSession() did not look up the session by token digest")
	}
}

func TestAuthenticateSessionRejectsUnverifiedMFAIdentity(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	store := &fakeStaffAuthStore{lookupIdentity: domain.StaffSessionIdentity{
		StaffID: 7, Email: "staff@example.test",
		ExpiresAt: now.Add(time.Hour), LastSeenAt: now.Add(-time.Minute),
	}}
	svc := NewStaffAuthService(store)
	svc.now = func() time.Time { return now }
	if _, err := svc.AuthenticateSession(context.Background(), strings.Repeat("B", 43)); !errors.Is(err, ErrInvalidStaffSession) {
		t.Fatalf("AuthenticateSession() error = %v, want unverified MFA session rejection", err)
	}
}

func TestAuthenticateSessionAppliesRoleSpecificIdleTimeout(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	token := strings.Repeat("A", 43)
	tests := []struct {
		name      string
		roles     []string
		lastSeen  time.Time
		wantError bool
	}{
		{name: "active administrator", roles: []string{"administrator"}, lastSeen: now.Add(-14 * time.Minute)},
		{name: "idle administrator", roles: []string{"administrator"}, lastSeen: now.Add(-16 * time.Minute), wantError: true},
		{name: "active curator", roles: []string{"curator"}, lastSeen: now.Add(-59 * time.Minute)},
		{name: "idle curator", roles: []string{"curator"}, lastSeen: now.Add(-61 * time.Minute), wantError: true},
		{name: "administrator role wins for combined account", roles: []string{"curator", "administrator"}, lastSeen: now.Add(-16 * time.Minute), wantError: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := &fakeStaffAuthStore{lookupIdentity: domain.StaffSessionIdentity{
				StaffID: 7, Email: "staff@example.test", Roles: tt.roles,
				ExpiresAt: now.Add(4 * time.Hour), LastSeenAt: tt.lastSeen,
				MFAAuthenticated: true,
			}}
			svc := NewStaffAuthService(store)
			svc.now = func() time.Time { return now }
			_, err := svc.AuthenticateSession(context.Background(), token)
			if tt.wantError && !errors.Is(err, ErrInvalidStaffSession) {
				t.Fatalf("AuthenticateSession error=%v, want invalid session", err)
			}
			if !tt.wantError && err != nil {
				t.Fatalf("AuthenticateSession error=%v, want success", err)
			}
		})
	}
}

func TestTouchSessionRejectsUnverifiedMFAIdentity(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	store := &fakeStaffAuthStore{}
	svc := NewStaffAuthService(store)
	svc.now = func() time.Time { return now }
	identity := domain.StaffSessionIdentity{
		StaffID: 42, Roles: []string{"administrator"}, LastSeenAt: now.Add(-time.Minute),
	}
	if err := svc.TouchSession(context.Background(), strings.Repeat("A", 43), identity); !errors.Is(err, ErrInvalidStaffSession) {
		t.Fatalf("TouchSession() error = %v, want unverified MFA session rejection", err)
	}
	if store.touchCalled {
		t.Fatal("unverified MFA session reached the session store")
	}
}

func TestTouchSessionUsesRoleSpecificIdleLimit(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	token := strings.Repeat("A", 43)
	store := &fakeStaffAuthStore{}
	svc := NewStaffAuthService(store)
	svc.now = func() time.Time { return now }
	identity := domain.StaffSessionIdentity{
		StaffID: 42, Roles: []string{"administrator"}, LastSeenAt: now.Add(-time.Minute),
		MFAAuthenticated: true,
	}
	if err := svc.TouchSession(context.Background(), token, identity); err != nil {
		t.Fatalf("TouchSession() error = %v", err)
	}
	if !store.touchCalled || store.touchedHash != auth.HashToken(token) || store.touchedIdle != staffAdministratorIdleTimeout {
		t.Fatalf("unexpected touch: called=%v idle=%s", store.touchCalled, store.touchedIdle)
	}
	identity.LastSeenAt = now.Add(-staffAdministratorIdleTimeout)
	store.touchCalled = false
	if err := svc.TouchSession(context.Background(), token, identity); !errors.Is(err, ErrInvalidStaffSession) {
		t.Fatalf("expired idle session touch error = %v, want invalid session", err)
	}
	if store.touchCalled {
		t.Fatal("expired idle session reached the store")
	}
}

func TestAuthenticateSessionRejectsMalformedExpiredAndUnknownSessions(t *testing.T) {
	validShape := strings.Repeat("B", 43)
	now := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	tests := []struct {
		name  string
		token string
		store *fakeStaffAuthStore
	}{
		{name: "empty token", token: "", store: &fakeStaffAuthStore{}},
		{name: "short token", token: "short", store: &fakeStaffAuthStore{}},
		{name: "invalid base64url", token: strings.Repeat("!", 43), store: &fakeStaffAuthStore{}},
		{name: "unknown session", token: validShape, store: &fakeStaffAuthStore{lookupErr: domain.ErrNotFound}},
		{name: "expired identity", token: validShape, store: &fakeStaffAuthStore{lookupIdentity: domain.StaffSessionIdentity{
			StaffID: 1, Email: "staff@example.test", ExpiresAt: now,
			MFAAuthenticated: true,
		}}},
		{name: "missing identity", token: validShape, store: &fakeStaffAuthStore{lookupIdentity: domain.StaffSessionIdentity{
			Email: "staff@example.test", ExpiresAt: now.Add(time.Hour),
			MFAAuthenticated: true,
		}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := NewStaffAuthService(tt.store)
			svc.now = func() time.Time { return now }
			if _, err := svc.AuthenticateSession(context.Background(), tt.token); !errors.Is(err, ErrInvalidStaffSession) {
				t.Fatalf("AuthenticateSession() error = %v, want ErrInvalidStaffSession", err)
			}
		})
	}
}

func TestStaffSessionManagementHashesCurrentTokenAndUsesAccountScope(t *testing.T) {
	token, digest, err := auth.NewSessionToken()
	if err != nil {
		t.Fatalf("create current session token: %v", err)
	}
	identity := domain.StaffSessionIdentity{
		StaffID: 73, Roles: []string{"administrator"}, MFAAuthenticated: true,
	}
	store := &fakeStaffAuthStore{
		sessionViews:       []domain.StaffSessionInfo{{ID: 1, IsCurrent: true}},
		revokedByIDCurrent: true,
		revokeOthersCount:  2,
	}
	svc := NewStaffAuthService(store)

	got, err := svc.ListSessions(context.Background(), identity, token)
	if err != nil || len(got) != 1 || got[0].ID != 1 {
		t.Fatalf("ListSessions() = (%+v, %v), want one session", got, err)
	}
	if store.listSessionsStaff != identity.StaffID || store.listSessionsHash != digest ||
		store.listSessionsIdle != staffAdministratorIdleTimeout {
		t.Fatalf("ListSessions store args = staff:%d hash-match:%v idle:%s",
			store.listSessionsStaff, store.listSessionsHash == digest, store.listSessionsIdle)
	}

	wasCurrent, err := svc.RevokeSession(context.Background(), identity.StaffID, 99, token)
	if err != nil || !wasCurrent || store.revokedByIDStaff != identity.StaffID ||
		store.revokedByID != 99 || store.revokedByIDHash != digest {
		t.Fatalf("RevokeSession() = (%v, %v), store args staff/id/hash=%d/%d/%v",
			wasCurrent, err, store.revokedByIDStaff, store.revokedByID, store.revokedByIDHash == digest)
	}

	count, err := svc.RevokeOtherSessions(context.Background(), identity.StaffID, token)
	if err != nil || count != 2 || store.revokeOthersStaff != identity.StaffID || store.revokeOthersHash != digest {
		t.Fatalf("RevokeOtherSessions() = (%d, %v), store staff/hash=%d/%v",
			count, err, store.revokeOthersStaff, store.revokeOthersHash == digest)
	}

	if _, err := svc.ListSessions(context.Background(), identity, "not-a-session-token"); !errors.Is(err, ErrInvalidStaffSession) {
		t.Fatalf("ListSessions(invalid token) error = %v, want ErrInvalidStaffSession", err)
	}
	identity.MFAAuthenticated = false
	if _, err := svc.ListSessions(context.Background(), identity, token); !errors.Is(err, ErrInvalidStaffSession) {
		t.Fatalf("ListSessions(unverified identity) error = %v, want ErrInvalidStaffSession", err)
	}
}
