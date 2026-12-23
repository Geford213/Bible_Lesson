package domain

import "time"

type StaffAuditOutcome string

const (
	StaffAuditOutcomeSuccess StaffAuditOutcome = "success"
	StaffAuditOutcomeDenied  StaffAuditOutcome = "denied"
	StaffAuditOutcomeFailure StaffAuditOutcome = "failure"
)

func (o StaffAuditOutcome) Valid() bool {
	return o == StaffAuditOutcomeSuccess ||
		o == StaffAuditOutcomeDenied ||
		o == StaffAuditOutcomeFailure
}

// StaffAuditEvent contains request metadata only. It must never contain
// request bodies, passwords, cookies, CSRF tokens, MFA codes or query strings.
type StaffAuditEvent struct {
	ID           int64
	OccurredAt   time.Time
	ActorStaffID *StaffID
	Action       string
	Outcome      StaffAuditOutcome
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
