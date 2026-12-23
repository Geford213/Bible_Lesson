package api

import (
	"context"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/application"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
)

func NewStaffPasswordFacade(useCases *application.StaffPasswordService) StaffPasswordChange {
	return &staffPasswordFacade{useCases: useCases}
}

type staffPasswordFacade struct {
	useCases *application.StaffPasswordService
}

var _ StaffPasswordChange = (*staffPasswordFacade)(nil)

func (f *staffPasswordFacade) ChangePassword(ctx context.Context, command ChangeStaffPasswordCommand) error {
	if f == nil || f.useCases == nil {
		return domain.ErrInvalidState
	}
	return f.useCases.ChangePassword(
		ctx,
		domain.StaffID(command.StaffID),
		command.CurrentPassword,
		command.NewPassword,
	)
}
