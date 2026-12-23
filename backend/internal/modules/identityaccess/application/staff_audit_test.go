package application

import (
	"context"
	"errors"
	"testing"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
)

type staffAuditRepositoryStub struct {
	actorID  domain.StaffID
	limit    int
	beforeID *int64
	page     domain.StaffAuditPage
	err      error
	calls    int
}

func (r *staffAuditRepositoryStub) ListStaffAuditEvents(
	_ context.Context,
	actorID domain.StaffID,
	limit int,
	beforeID *int64,
) (domain.StaffAuditPage, error) {
	r.calls++
	r.actorID, r.limit, r.beforeID = actorID, limit, beforeID
	return r.page, r.err
}

func TestStaffAuditServiceUsesDefaultPageSize(t *testing.T) {
	repository := &staffAuditRepositoryStub{
		page: domain.StaffAuditPage{Events: []domain.StaffAuditEvent{{ID: 17}}},
	}
	service := NewStaffAuditService(repository)

	page, err := service.ListStaffAuditEvents(context.Background(), 42, 0, nil)
	if err != nil {
		t.Fatalf("ListStaffAuditEvents() error = %v", err)
	}
	if repository.calls != 1 || repository.actorID != 42 || repository.limit != 50 || repository.beforeID != nil {
		t.Fatalf("unexpected repository query: %+v", repository)
	}
	if len(page.Events) != 1 || page.Events[0].ID != 17 {
		t.Fatalf("unexpected audit page: %+v", page)
	}
}

func TestStaffAuditServicePassesCursorAndLimit(t *testing.T) {
	repository := &staffAuditRepositoryStub{}
	service := NewStaffAuditService(repository)
	beforeID := int64(900)

	if _, err := service.ListStaffAuditEvents(context.Background(), 3, 25, &beforeID); err != nil {
		t.Fatalf("ListStaffAuditEvents() error = %v", err)
	}
	if repository.limit != 25 || repository.beforeID == nil || *repository.beforeID != beforeID {
		t.Fatalf("limit/cursor were not preserved: limit=%d beforeID=%v", repository.limit, repository.beforeID)
	}
}

func TestStaffAuditServiceRejectsInvalidQuery(t *testing.T) {
	repository := &staffAuditRepositoryStub{}
	service := NewStaffAuditService(repository)
	invalidCursor := int64(0)
	cases := []struct {
		actor  domain.StaffID
		limit  int
		cursor *int64
	}{
		{actor: 0, limit: 50},
		{actor: 1, limit: -1},
		{actor: 1, limit: 101},
		{actor: 1, limit: 50, cursor: &invalidCursor},
	}
	for _, test := range cases {
		if _, err := service.ListStaffAuditEvents(context.Background(), test.actor, test.limit, test.cursor); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("ListStaffAuditEvents(%+v) error = %v, want ErrInvalidInput", test, err)
		}
	}
	if repository.calls != 0 {
		t.Fatalf("invalid queries reached repository %d times", repository.calls)
	}
}

func TestStaffAuditServiceFailsClosedWithoutRepository(t *testing.T) {
	service := NewStaffAuditService(nil)
	if _, err := service.ListStaffAuditEvents(context.Background(), 1, 50, nil); !errors.Is(err, domain.ErrInvalidState) {
		t.Fatalf("ListStaffAuditEvents() error = %v, want ErrInvalidState", err)
	}
}
