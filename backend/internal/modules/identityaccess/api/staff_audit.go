package api

import (
	"context"
	"time"
)

type StaffAuditEvent struct {
	ID           int64
	OccurredAt   time.Time
	ActorStaffID *int64
	Action       string
	Outcome      string
	Method       string
	Path         string
	StatusCode   int
	SourceIP     string
	UserAgent    string
}

type StaffAuditPage struct {
	Events       []StaffAuditEvent
	NextBeforeID *int64
}

type ListStaffAuditEventsCommand struct {
	ActorID  int64
	Limit    int
	BeforeID *int64
}

type StaffAuditAdministration interface {
	ListStaffAuditEvents(context.Context, ListStaffAuditEventsCommand) (StaffAuditPage, error)
}
