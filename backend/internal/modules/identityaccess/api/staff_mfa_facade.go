package api

import (
	"context"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/application"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
)

func NewStaffMFAFacade(useCases *application.StaffMFAService) StaffMFAAdministration {
	return &staffMFAFacade{useCases: useCases}
}

type staffMFAFacade struct {
	useCases *application.StaffMFAService
}

var _ StaffMFAAdministration = (*staffMFAFacade)(nil)

func (f *staffMFAFacade) GetStatus(ctx context.Context, staffID int64) (StaffMFAStatus, error) {
	if f == nil || f.useCases == nil {
		return StaffMFAStatus{}, domain.ErrInvalidState
	}
	status, err := f.useCases.GetStatus(ctx, domain.StaffID(staffID))
	if err != nil {
		return StaffMFAStatus{}, err
	}
	return StaffMFAStatus{
		Enabled: status.Enabled, DeviceConnected: status.DeviceConnected,
		ConfiguredAt: status.ConfiguredAt, RecoveryCodesRemaining: status.RecoveryCodesRemaining,
		RecoveryCodesLastRotatedAt: status.RecoveryCodesLastRotatedAt,
		DeviceRotationPending:      status.DeviceRotationPending,
		DeviceRotationID:           status.DeviceRotationID,
		DeviceRotationExpiresAt:    status.DeviceRotationExpiresAt,
	}, nil
}

func (f *staffMFAFacade) StartDeviceRotation(
	ctx context.Context,
	command StartStaffMFADeviceRotationCommand,
) (StaffMFADeviceRotation, error) {
	if f == nil || f.useCases == nil {
		return StaffMFADeviceRotation{}, domain.ErrInvalidState
	}
	grant, err := f.useCases.StartDeviceRotation(
		ctx, domain.StaffID(command.StaffID), command.SessionToken,
		command.CurrentPassword, command.CurrentTOTP,
	)
	if err != nil {
		return StaffMFADeviceRotation{}, err
	}
	return StaffMFADeviceRotation{
		RotationID: grant.RotationID, TOTPSecret: grant.TOTPSecret,
		TOTPUri: grant.TOTPUri, ExpiresAt: grant.ExpiresAt,
	}, nil
}

func (f *staffMFAFacade) CompleteDeviceRotation(
	ctx context.Context,
	command CompleteStaffMFADeviceRotationCommand,
) ([]string, error) {
	if f == nil || f.useCases == nil {
		return nil, domain.ErrInvalidState
	}
	return f.useCases.CompleteDeviceRotation(
		ctx, domain.StaffID(command.StaffID), command.RotationID,
		command.SessionToken, command.NewTOTP,
	)
}

func (f *staffMFAFacade) CancelDeviceRotation(
	ctx context.Context,
	command CancelStaffMFADeviceRotationCommand,
) error {
	if f == nil || f.useCases == nil {
		return domain.ErrInvalidState
	}
	return f.useCases.CancelDeviceRotation(
		ctx, domain.StaffID(command.StaffID), command.RotationID, command.SessionToken,
	)
}

func (f *staffMFAFacade) RotateRecoveryCodes(
	ctx context.Context,
	command RotateStaffMFARecoveryCodesCommand,
) ([]string, error) {
	if f == nil || f.useCases == nil {
		return nil, domain.ErrInvalidState
	}
	return f.useCases.RotateRecoveryCodes(
		ctx, domain.StaffID(command.StaffID), command.SessionToken,
		command.CurrentPassword, command.CurrentTOTP,
	)
}

func (f *staffMFAFacade) ResetStaffMFA(
	ctx context.Context,
	command ResetStaffMFACommand,
) error {
	if f == nil || f.useCases == nil {
		return domain.ErrInvalidState
	}
	return f.useCases.ResetStaffMFA(
		ctx, domain.StaffID(command.ActorID), domain.StaffID(command.TargetID),
		command.SessionToken, command.CurrentPassword, command.CurrentTOTP,
		command.ConfirmationEmail, command.Reason,
	)
}
