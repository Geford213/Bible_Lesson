package repository

import (
	"context"

	platformpostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/platform/postgres"
)

// withinReferralSystemTransaction runs referral redemption with the trusted
// system pool because the operation spans student, staff, Mentorship and
// Conversations data. A Student Unit of Work cannot be silently reused here:
// it carries a narrower role and RLS identity than this cross-module command.
func (r *StaffManagementRepository) withinReferralSystemTransaction(
	ctx context.Context,
	work func(context.Context, platformpostgres.Executor) error,
) error {
	if r == nil || r.pool == nil || r.systemRunner == nil || ctx == nil || work == nil {
		return ErrInvalidState
	}
	if _, studentScoped := ctx.Value(studentRLSContextKey{}).(studentRLSIdentity); studentScoped {
		return ErrInvalidState
	}
	if _, _, studentTransaction := platformpostgres.StudentTransactionFromContext(ctx); studentTransaction {
		return ErrInvalidState
	}

	return withinPlatformTransaction(withSystemAccess(ctx), r.systemRunner, work)
}
