package httpserver

import (
	"context"
	"errors"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	mentorshipapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/mentorship/api"
)

type mentorshipMiniAppStudentAssignmentProvisioner struct {
	mentorship mentorshipapi.Mentorship
}

func NewMentorshipMiniAppStudentAssignmentProvisioner(
	mentorship mentorshipapi.Mentorship,
) MiniAppStudentAssignmentProvisioner {
	if mentorship == nil {
		return nil
	}
	return &mentorshipMiniAppStudentAssignmentProvisioner{mentorship: mentorship}
}

func (a *mentorshipMiniAppStudentAssignmentProvisioner) EnsureCuratorAssigned(
	ctx context.Context,
	studentID int64,
) error {
	if a == nil || a.mentorship == nil {
		return domain.ErrInvalidState
	}
	err := a.mentorship.EnsureStudentAssigned(ctx, studentID)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, mentorshipapi.ErrNoCurator):
		return domain.ErrNoCurator
	case errors.Is(err, mentorshipapi.ErrInvalidInput):
		return domain.ErrInvalidInput
	case errors.Is(err, mentorshipapi.ErrNotFound):
		return domain.ErrNotFound
	case errors.Is(err, mentorshipapi.ErrConflict), errors.Is(err, mentorshipapi.ErrInvalidState):
		return domain.ErrInvalidState
	default:
		return err
	}
}

var _ MiniAppStudentAssignmentProvisioner = (*mentorshipMiniAppStudentAssignmentProvisioner)(nil)
