package application

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/ports"
)

const (
	telegramInitDataMaxAge     = 10 * time.Minute
	telegramInitDataFutureSkew = time.Minute
	studentSessionTTL          = 12 * time.Hour
	maxTelegramInitDataSize    = 8 << 10
)

// StudentSessionService issues and validates server-side Mini App sessions.
// Browser cookies remain opaque; Redis receives only SHA-256 token digests.
type StudentSessionService struct {
	verifier ports.TelegramWebAppVerifier
	sessions ports.MiniAppSessionRepository
	tokens   ports.OpaqueTokenManager
	clock    ports.Clock
}

func NewStudentSessionService(
	verifier ports.TelegramWebAppVerifier,
	sessions ports.MiniAppSessionRepository,
	tokens ports.OpaqueTokenManager,
	clock ports.Clock,
) *StudentSessionService {
	return &StudentSessionService{
		verifier: verifier,
		sessions: sessions,
		tokens:   tokens,
		clock:    clock,
	}
}

func (s *StudentSessionService) CreateFromInitData(
	ctx context.Context,
	initData string,
) (domain.StudentSessionGrant, error) {
	if s == nil || s.verifier == nil || s.sessions == nil || s.tokens == nil || s.clock == nil {
		return domain.StudentSessionGrant{}, domain.ErrInvalidState
	}
	if strings.TrimSpace(initData) == "" || len(initData) > maxTelegramInitDataSize {
		return domain.StudentSessionGrant{}, domain.ErrUnauthenticated
	}

	verified, err := s.verifier.Verify(ctx, initData)
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return domain.StudentSessionGrant{}, err
	}
	if err != nil || !verified.User.ID.Valid() || verified.AuthDate.IsZero() || verified.ReplayDigest == ([32]byte{}) {
		return domain.StudentSessionGrant{}, domain.ErrUnauthenticated
	}

	now := s.clock.Now()
	age := now.Sub(verified.AuthDate)
	if age > telegramInitDataMaxAge || age < -telegramInitDataFutureSkew {
		return domain.StudentSessionGrant{}, domain.ErrUnauthenticated
	}

	token, tokenHash, err := s.tokens.NewToken()
	if err != nil {
		return domain.StudentSessionGrant{}, err
	}
	if !validSessionToken(token) || tokenHash == ([32]byte{}) {
		return domain.StudentSessionGrant{}, domain.ErrInvalidState
	}

	expiresAt := now.UTC().Add(studentSessionTTL)
	_, err = s.sessions.Create(ctx, tokenHash, verified.ReplayDigest, verified.User, expiresAt)
	if errors.Is(err, domain.ErrInitDataReplay) {
		return domain.StudentSessionGrant{}, domain.ErrInitDataReplay
	}
	if err != nil {
		return domain.StudentSessionGrant{}, err
	}

	return domain.StudentSessionGrant{Token: token, ExpiresAt: expiresAt}, nil
}

func (s *StudentSessionService) AuthenticateSession(
	ctx context.Context,
	token string,
) (domain.StudentSession, error) {
	if s == nil || s.sessions == nil || s.tokens == nil || s.clock == nil {
		return domain.StudentSession{}, domain.ErrInvalidState
	}
	if !validSessionToken(token) {
		return domain.StudentSession{}, domain.ErrInvalidMiniAppSession
	}
	session, err := s.sessions.GetByTokenHash(ctx, s.tokens.HashToken(token))
	if errors.Is(err, domain.ErrNotFound) || errors.Is(err, domain.ErrInvalidMiniAppSession) {
		return domain.StudentSession{}, domain.ErrInvalidMiniAppSession
	}
	if err != nil {
		return domain.StudentSession{}, err
	}
	if !session.User.ID.Valid() || session.ExpiresAt.IsZero() || !session.ExpiresAt.After(s.clock.Now()) {
		return domain.StudentSession{}, domain.ErrInvalidMiniAppSession
	}
	return session, nil
}

func (s *StudentSessionService) RevokeSession(ctx context.Context, token string) error {
	if s == nil || s.sessions == nil || s.tokens == nil {
		return domain.ErrInvalidState
	}
	// Preserve logout idempotency for absent or malformed cookies.
	if !validSessionToken(token) {
		return nil
	}
	return s.sessions.RevokeByTokenHash(ctx, s.tokens.HashToken(token))
}

func (s *StudentSessionService) RevokeAllForTelegramUser(
	ctx context.Context,
	telegramID domain.TelegramUserID,
) error {
	if s == nil || s.sessions == nil {
		return domain.ErrInvalidState
	}
	if !telegramID.Valid() {
		return domain.ErrInvalidInput
	}
	return s.sessions.RevokeAllForTelegramUser(ctx, telegramID)
}

func validSessionToken(token string) bool {
	if len(token) != base64.RawURLEncoding.EncodedLen(32) {
		return false
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != 32 {
		return false
	}
	return base64.RawURLEncoding.EncodeToString(raw) == token
}
