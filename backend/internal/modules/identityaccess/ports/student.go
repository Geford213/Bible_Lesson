package ports

import (
	"context"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
)

// StudentIdentityRepository persists only the student identity/profile
// aggregate. Learning and curator-assignment data belong to other modules.
type StudentIdentityRepository interface {
	EnsureByTelegramID(context.Context, domain.EnsureStudent) (domain.Student, error)
	GetByID(context.Context, domain.StudentID) (domain.Student, error)
	GetByTelegramID(context.Context, domain.TelegramUserID) (domain.Student, error)
	UpdateProfile(context.Context, domain.UpdateStudentProfile) (domain.Student, error)
}

// MiniAppSessionRepository stores server-side sessions by token digest and
// consumes the signed Telegram initData digest once to prevent replay.
type MiniAppSessionRepository interface {
	Create(
		context.Context,
		[32]byte, // token digest
		[32]byte, // signed initData digest
		domain.TelegramUser,
		time.Time, // expiry
	) (domain.StudentSession, error)
	GetByTokenHash(context.Context, [32]byte) (domain.StudentSession, error)
	RevokeByTokenHash(context.Context, [32]byte) error
	RevokeAllForTelegramUser(context.Context, domain.TelegramUserID) error
}
