package api

import (
	"context"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/application"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
)

func NewStaffAuditFacade(useCases *application.StaffAuditService) StaffAuditAdministration {
	return &staffAuditFacade{useCases: useCases}
}

type staffAuditFacade struct {
	useCases *application.StaffAuditService
}

var _ StaffAuditAdministration = (*staffAuditFacade)(nil)

func (f *staffAuditFacade) ListStaffAuditEvents(
	ctx context.Context,
	command ListStaffAuditEventsCommand,
) (StaffAuditPage, error) {
	if f == nil || f.useCases == nil {
		return StaffAuditPage{}, domain.ErrInvalidState
	}
	page, err := f.useCases.ListStaffAuditEvents(
		ctx, domain.StaffID(command.ActorID), command.Limit, command.BeforeID,
	)
	if err != nil {
		return StaffAuditPage{}, err
	}
	result := StaffAuditPage{
		Events:       make([]StaffAuditEvent, 0, len(page.Events)),
		NextBeforeID: page.NextBeforeID,
	}
	for _, event := range page.Events {
		var actorID *int64
		if event.ActorStaffID != nil {
			value := int64(*event.ActorStaffID)
			actorID = &value
		}
		result.Events = append(result.Events, StaffAuditEvent{
			ID: event.ID, OccurredAt: event.OccurredAt, ActorStaffID: actorID,
			Action: event.Action, Outcome: string(event.Outcome), Method: event.Method,
			Path: event.Path, StatusCode: event.StatusCode,
			SourceIP: event.SourceIP, UserAgent: event.UserAgent,
		})
	}
	return result, nil
}
