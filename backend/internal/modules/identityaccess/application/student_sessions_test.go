package application

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
)

type fixedClock struct{ now time.Time }

func (c fixedClock) Now() time.Time { return c.now }

type telegramVerifierStub struct {
	verified domain.VerifiedTelegramInitData
	err      error
}

func (v telegramVerifierStub) Verify(context.Context, string) (domain.VerifiedTelegramInitData, error) {
	return v.verified, v.err
}

type opaqueTokenStub struct {
	token string
	hash  [32]byte
	err   error
}

func (t opaqueTokenStub) NewToken() (string, [32]byte, error) {
	return t.token, t.hash, t.err
}
func (t opaqueTokenStub) HashToken(string) [32]byte { return t.hash }

type miniAppSessionStoreStub struct {
	createdUser   domain.TelegramUser
	createdExpiry time.Time
	createErr     error
	session       domain.StudentSession
	getErr        error
	revokedHash   [32]byte
	revokeAllID   domain.TelegramUserID
}

func (s *miniAppSessionStoreStub) Create(
	_ context.Context,
	_ [32]byte,
	_ [32]byte,
	user domain.TelegramUser,
	expiresAt time.Time,
) (domain.StudentSession, error) {
	s.createdUser, s.createdExpiry = user, expiresAt
	return domain.StudentSession{User: user, ExpiresAt: expiresAt}, s.createErr
}
func (s *miniAppSessionStoreStub) GetByTokenHash(context.Context, [32]byte) (domain.StudentSession, error) {
	return s.session, s.getErr
}
func (s *miniAppSessionStoreStub) RevokeByTokenHash(_ context.Context, digest [32]byte) error {
	s.revokedHash = digest
	return nil
}
func (s *miniAppSessionStoreStub) RevokeAllForTelegramUser(_ context.Context, id domain.TelegramUserID) error {
	s.revokeAllID = id
	return nil
}

func TestCreateFromInitDataIssuesTwelveHourSession(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	var tokenHash, replayDigest [32]byte
	tokenHash[0], replayDigest[0] = 1, 2
	user := domain.TelegramUser{ID: 123}
	store := &miniAppSessionStoreStub{}
	service := NewStudentSessionService(
		telegramVerifierStub{verified: domain.VerifiedTelegramInitData{
			User: user, AuthDate: now, ReplayDigest: replayDigest,
		}},
		store,
		opaqueTokenStub{token: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", hash: tokenHash},
		fixedClock{now: now},
	)

	grant, err := service.CreateFromInitData(context.Background(), "signed-init-data")
	if err != nil {
		t.Fatalf("CreateFromInitData() error = %v", err)
	}
	if grant.ExpiresAt.Sub(now) != 12*time.Hour {
		t.Fatalf("session TTL = %v, want 12h", grant.ExpiresAt.Sub(now))
	}
	if store.createdUser.ID != user.ID || !store.createdExpiry.Equal(grant.ExpiresAt) {
		t.Fatal("session repository did not receive the verified identity and expiry")
	}
}

func TestCreateFromInitDataRejectsExpiredAndReplayedPayloads(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	var digest [32]byte
	digest[0] = 1
	verified := domain.VerifiedTelegramInitData{
		User: domain.TelegramUser{ID: 123}, AuthDate: now.Add(-11 * time.Minute), ReplayDigest: digest,
	}
	store := &miniAppSessionStoreStub{}
	service := NewStudentSessionService(
		telegramVerifierStub{verified: verified},
		store,
		opaqueTokenStub{token: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", hash: digest},
		fixedClock{now: now},
	)
	if _, err := service.CreateFromInitData(context.Background(), "signed"); !errors.Is(err, domain.ErrUnauthenticated) {
		t.Fatalf("expired initData error = %v, want ErrUnauthenticated", err)
	}

	verified.AuthDate = now
	store.createErr = domain.ErrInitDataReplay
	service.verifier = telegramVerifierStub{verified: verified}
	if _, err := service.CreateFromInitData(context.Background(), "signed"); !errors.Is(err, domain.ErrInitDataReplay) {
		t.Fatalf("replayed initData error = %v, want ErrInitDataReplay", err)
	}
}

func TestAuthenticateSessionRejectsMalformedTokenAndExpiredSession(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	var digest [32]byte
	digest[0] = 1
	store := &miniAppSessionStoreStub{
		session: domain.StudentSession{
			User:      domain.TelegramUser{ID: 123},
			ExpiresAt: now.Add(-time.Second),
		},
	}
	service := NewStudentSessionService(
		telegramVerifierStub{},
		store,
		opaqueTokenStub{hash: digest},
		fixedClock{now: now},
	)

	if _, err := service.AuthenticateSession(context.Background(), "bad"); !errors.Is(err, domain.ErrInvalidMiniAppSession) {
		t.Fatalf("malformed token error = %v, want ErrInvalidMiniAppSession", err)
	}
	if _, err := service.AuthenticateSession(context.Background(), "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"); !errors.Is(err, domain.ErrInvalidMiniAppSession) {
		t.Fatalf("expired session error = %v, want ErrInvalidMiniAppSession", err)
	}
}
