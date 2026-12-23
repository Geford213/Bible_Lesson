package postgres

import (
	"context"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/ports"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// StaffAudit is a read-only adapter for the append-only HTTP staff audit log.
// Authorization is checked in a repeatable-read transaction so a stale or
// inactive administrator cannot use a request to read historical entries.
type StaffAudit struct {
	pool *pgxpool.Pool
}

func NewStaffAudit(pool *pgxpool.Pool) *StaffAudit {
	return &StaffAudit{pool: pool}
}

var _ ports.StaffAuditRepository = (*StaffAudit)(nil)

func (r *StaffAudit) ListStaffAuditEvents(
	ctx context.Context,
	actorID domain.StaffID,
	limit int,
	beforeID *int64,
) (domain.StaffAuditPage, error) {
	if r == nil || r.pool == nil {
		return domain.StaffAuditPage{}, domain.ErrInvalidState
	}
	if !actorID.Valid() || limit < 1 || limit > 100 || (beforeID != nil && *beforeID <= 0) {
		return domain.StaffAuditPage{}, domain.ErrInvalidInput
	}

	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{
		IsoLevel:   pgx.RepeatableRead,
		AccessMode: pgx.ReadOnly,
	})
	if err != nil {
		return domain.StaffAuditPage{}, mapStaffRepositoryError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	const authorizationQuery = "SELECT EXISTS (" +
		" SELECT 1" +
		" FROM public.staff_accounts account" +
		" JOIN public.staff_role_assignments assignment" +
		"   ON assignment.staff_id = account.id" +
		"  AND assignment.revoked_at IS NULL" +
		" JOIN public.staff_roles role" +
		"   ON role.id = assignment.role_id" +
		"  AND role.role_code = 'administrator'" +
		" WHERE account.id = $1 AND account.account_status = 'active'" +
		")"
	var isAdministrator bool
	if err := tx.QueryRow(ctx, authorizationQuery, int64(actorID)).Scan(&isAdministrator); err != nil {
		return domain.StaffAuditPage{}, mapStaffRepositoryError(err)
	}
	if !isAdministrator {
		return domain.StaffAuditPage{}, domain.ErrInvalidState
	}

	const pageQuery = "SELECT id, occurred_at, actor_staff_id, action, outcome, " +
		"http_method, request_path, status_code, COALESCE(host(source_ip), ''), user_agent " +
		"FROM public.staff_audit_events " +
		"WHERE ($1::bigint IS NULL OR id < $1) " +
		"ORDER BY id DESC LIMIT $2"
	rows, err := tx.Query(ctx, pageQuery, beforeID, limit)
	if err != nil {
		return domain.StaffAuditPage{}, mapStaffRepositoryError(err)
	}
	defer rows.Close()

	events := make([]domain.StaffAuditEvent, 0, limit)
	for rows.Next() {
		var event domain.StaffAuditEvent
		var actorIDValue pgtype.Int8
		var outcome string
		if err := rows.Scan(
			&event.ID, &event.OccurredAt, &actorIDValue, &event.Action,
			&outcome, &event.Method, &event.Path, &event.StatusCode,
			&event.SourceIP, &event.UserAgent,
		); err != nil {
			return domain.StaffAuditPage{}, mapStaffRepositoryError(err)
		}
		event.Outcome = domain.StaffAuditOutcome(outcome)
		if actorIDValue.Valid {
			staffID := domain.StaffID(actorIDValue.Int64)
			event.ActorStaffID = &staffID
		}
		events = append(events, event)
	}
	if err := rows.Err(); err != nil {
		return domain.StaffAuditPage{}, mapStaffRepositoryError(err)
	}

	page := domain.StaffAuditPage{Events: events}
	if len(events) > 0 {
		next := events[len(events)-1].ID
		page.NextBeforeID = &next
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.StaffAuditPage{}, mapStaffRepositoryError(err)
	}
	return page, nil
}
