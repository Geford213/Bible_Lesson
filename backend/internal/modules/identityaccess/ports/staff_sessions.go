package ports

import (
	"context"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
)

// StaffSessionRepository persists opaque staff sessions using only token
// digests. Session reads must return current active roles and fail closed for
// inactive accounts, expired sessions or sessions without completed MFA.
type StaffSessionRepository interface {
	CreateSession(context.Context, domain.StaffSession) error
	GetActiveSessionByTokenHash(context.Context, [32]byte) (domain.StaffPrincipal, time.Time, time.Time, [32]byte, error)
	TouchSessionByTokenHash(context.Context, [32]byte, time.Duration) error
	RevokeSessionByTokenHash(context.Context, [32]byte) error
	ListActiveSessions(context.Context, domain.StaffID, [32]byte, time.Duration) ([]domain.StaffSessionInfo, error)
	RevokeSessionByID(context.Context, domain.StaffID, int64, [32]byte) (bool, error)
	RevokeOtherSessions(context.Context, domain.StaffID, [32]byte) (int64, error)
}
