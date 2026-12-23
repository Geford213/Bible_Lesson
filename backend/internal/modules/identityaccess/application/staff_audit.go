package application

import (
	"context"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/ports"
)

const (
	defaultStaffAuditPageSize = 50
	maxStaffAuditPageSize     = 100
)

// StaffAuditService provides cursor-based, read-only access to the HTTP staff
// audit log. Administrator authorization is independently enforced by the
// repository in the same database transaction as the page query.
type StaffAuditService struct {
	audit ports.StaffAuditRepository
}

func NewStaffAuditService(audit ports.StaffAuditRepository) *StaffAuditService {
	return &StaffAuditService{audit: audit}
}

func (s *StaffAuditService) ListStaffAuditEvents(
	ctx context.Context,
	actorID domain.StaffID,
	limit int,
	beforeID *int64,
) (domain.StaffAuditPage, error) {
	if s == nil || s.audit == nil {
		return domain.StaffAuditPage{}, domain.ErrInvalidState
	}
	if !actorID.Valid() {
		return domain.StaffAuditPage{}, domain.ErrInvalidInput
	}
	if limit == 0 {
		limit = defaultStaffAuditPageSize
	}
	if limit < 1 || limit > maxStaffAuditPageSize {
		return domain.StaffAuditPage{}, domain.ErrInvalidInput
	}
	if beforeID != nil && *beforeID <= 0 {
		return domain.StaffAuditPage{}, domain.ErrInvalidInput
	}
	return s.audit.ListStaffAuditEvents(ctx, actorID, limit, beforeID)
}
