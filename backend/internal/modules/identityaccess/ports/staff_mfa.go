package ports

import (
	"context"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
)

// StaffMFARepository owns the durable state transitions for challenges,
// enrollment, TOTP replay protection, recovery codes and device rotation.
// Counter consumption and session creation must be atomic in completion calls.
type StaffMFARepository interface {
	CreateMFAChallenge(context.Context, [32]byte, domain.StaffMFAChallenge) error
	GetMFAChallenge(context.Context, [32]byte) (domain.StaffMFAChallenge, error)
	GetMFAChallengeStaffID(context.Context, [32]byte) (domain.StaffID, error)
	GetMFASecretCiphertext(context.Context, domain.StaffID) ([]byte, error)
	CompleteMFAEnrollment(context.Context, [32]byte, domain.StaffID, []byte, int64, [][32]byte, domain.StaffSession) error
	CompleteMFALogin(context.Context, [32]byte, domain.StaffID, *int64, *[32]byte, domain.StaffSession) error
	RecordStaffMFAReauthentication(context.Context, domain.StaffID, [32]byte, int64, int64) error
	GetStaffMFAStatus(context.Context, domain.StaffID) (domain.StaffMFAStatus, error)
	StartStaffMFADeviceRotation(context.Context, domain.StaffID, [32]byte, int64, []byte, time.Time) (int64, error)
	GetStaffMFADeviceRotation(context.Context, domain.StaffID, int64) (domain.StaffMFADeviceRotation, error)
	CompleteStaffMFADeviceRotation(context.Context, domain.StaffID, int64, [32]byte, int64, [][32]byte) error
	CancelStaffMFADeviceRotation(context.Context, domain.StaffID, int64, [32]byte) error
	RotateStaffMFARecoveryCodes(context.Context, domain.StaffID, int64, [32]byte, [][32]byte) error
}
