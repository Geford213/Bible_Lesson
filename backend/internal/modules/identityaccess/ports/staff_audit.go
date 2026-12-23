package ports

import (
	"context"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
)

// StaffAuditRepository exposes the append-only HTTP staff audit log.
// Implementations must verify that actorID is an active administrator inside
// the same read transaction used to fetch the page.
type StaffAuditRepository interface {
	ListStaffAuditEvents(
		context.Context,
		domain.StaffID,
		int,
		*int64,
	) (domain.StaffAuditPage, error)
}
