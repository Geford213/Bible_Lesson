package repo

import (
	"context"
	"errors"
	"fmt"

	"github.com/Quantum103/Tele_arch/auth-service/internal/domain"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrNotFound            = domain.ErrNotFound
	ErrConflict            = domain.ErrConflict
	ErrInvalidInput        = domain.ErrInvalidInput
	ErrInvalidState        = domain.ErrInvalidState
	ErrDatabaseUnavailable = errors.New("authentication PostgreSQL database is unavailable")
)

type pgxDatabase interface {
	BeginTx(context.Context, pgx.TxOptions) (pgx.Tx, error)
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
	Ping(context.Context) error
}

// unavailablePool is deliberately fail-closed. It lets the application wire a
// concrete AuthAPI even when configuration is absent, while every persistence
// operation returns an error and readiness remains false.
type unavailablePool struct {
	cause error
}

func (p unavailablePool) unavailable() error {
	if p.cause != nil {
		return p.cause
	}
	return ErrDatabaseUnavailable
}

func (p unavailablePool) BeginTx(context.Context, pgx.TxOptions) (pgx.Tx, error) {
	return nil, p.unavailable()
}

func (p unavailablePool) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, p.unavailable()
}

func (p unavailablePool) Query(context.Context, string, ...any) (pgx.Rows, error) {
	return nil, p.unavailable()
}

func (p unavailablePool) QueryRow(context.Context, string, ...any) pgx.Row {
	return unavailableRow{err: p.unavailable()}
}

func (p unavailablePool) Ping(context.Context) error {
	return p.unavailable()
}

type unavailableRow struct {
	err error
}

func (r unavailableRow) Scan(...any) error {
	return r.err
}

// CheckReady verifies connectivity, the complete staff-auth schema, required
// runtime grants, and the least-privilege database identity. Auth Service must
// connect only as the dedicated auth_runtime role, never as a shared runtime,
// a superuser, or any BYPASSRLS role.
func (r *StaffAuthRepository) CheckReady(ctx context.Context) error {
	if r == nil || r.pool == nil {
		return ErrDatabaseUnavailable
	}
	if err := r.pool.Ping(ctx); err != nil {
		return fmt.Errorf("ping authentication PostgreSQL: %w", err)
	}

	var currentRole string
	var bypassRLS, superuser bool
	if err := r.pool.QueryRow(ctx, `
		SELECT current_user, role.rolbypassrls, role.rolsuper
		FROM pg_roles AS role
		WHERE role.rolname = current_user
	`).Scan(&currentRole, &bypassRLS, &superuser); err != nil {
		return fmt.Errorf("inspect authentication PostgreSQL role: %w", err)
	}
	if err := validateAuthRoleIdentity(currentRole, bypassRLS, superuser); err != nil {
		return err
	}

	var schemaReady bool
	if err := r.pool.QueryRow(ctx, `
		SELECT to_regclass('public.staff_accounts') IS NOT NULL
		   AND to_regclass('public.staff_roles') IS NOT NULL
		   AND to_regclass('public.staff_role_assignments') IS NOT NULL
		   AND to_regclass('public.staff_sessions') IS NOT NULL
		   AND to_regclass('public.staff_mfa_challenges') IS NOT NULL
		   AND to_regclass('public.staff_mfa_recovery_codes') IS NOT NULL
		   AND to_regclass('public.staff_mfa_device_rotations') IS NOT NULL
		   AND to_regclass('public.audit_events') IS NOT NULL
	`).Scan(&schemaReady); err != nil {
		return fmt.Errorf("inspect authentication PostgreSQL schema: %w", err)
	}
	if !schemaReady {
		return errors.New("required staff authentication tables are not installed")
	}

	var privilegesReady bool
	if err := r.pool.QueryRow(ctx, `
		SELECT
			has_table_privilege(current_user, 'public.staff_accounts', 'SELECT')
			AND has_table_privilege(current_user, 'public.staff_accounts', 'UPDATE')
			AND has_table_privilege(current_user, 'public.staff_roles', 'SELECT')
			AND has_table_privilege(current_user, 'public.staff_role_assignments', 'SELECT')
			AND has_table_privilege(current_user, 'public.staff_sessions', 'SELECT')
			AND has_table_privilege(current_user, 'public.staff_sessions', 'INSERT')
			AND has_table_privilege(current_user, 'public.staff_sessions', 'UPDATE')
			AND has_table_privilege(current_user, 'public.staff_mfa_challenges', 'SELECT')
			AND has_table_privilege(current_user, 'public.staff_mfa_challenges', 'INSERT')
			AND has_table_privilege(current_user, 'public.staff_mfa_challenges', 'UPDATE')
			AND has_table_privilege(current_user, 'public.staff_mfa_challenges', 'DELETE')
			AND has_table_privilege(current_user, 'public.staff_mfa_recovery_codes', 'SELECT')
			AND has_table_privilege(current_user, 'public.staff_mfa_recovery_codes', 'INSERT')
			AND has_table_privilege(current_user, 'public.staff_mfa_recovery_codes', 'DELETE')
			AND has_table_privilege(current_user, 'public.staff_mfa_device_rotations', 'SELECT')
			AND has_table_privilege(current_user, 'public.staff_mfa_device_rotations', 'INSERT')
			AND has_table_privilege(current_user, 'public.staff_mfa_device_rotations', 'UPDATE')
			AND has_table_privilege(current_user, 'public.audit_events', 'INSERT')
	`).Scan(&privilegesReady); err != nil {
		return fmt.Errorf("inspect authentication PostgreSQL privileges: %w", err)
	}
	if !privilegesReady {
		return errors.New("auth_runtime is missing required staff authentication table privileges")
	}
	return nil
}

func mapDatabaseError(operation string, err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23505":
			return fmt.Errorf("%s: %w", operation, ErrConflict)
		case "23503", "23514", "22P02":
			return fmt.Errorf("%s: %w", operation, ErrInvalidInput)
		}
	}
	return fmt.Errorf("%s: %w", operation, err)
}

var _ pgxDatabase = (*pgxpool.Pool)(nil)

func validateAuthRoleIdentity(currentRole string,bypassRLS,superuser bool)error{
 if currentRole!="auth_runtime"||bypassRLS||superuser{
  return fmt.Errorf("authentication database must connect as auth_runtime with NOSUPERUSER and NOBYPASSRLS (current role %q, bypassrls=%t, superuser=%t)",currentRole,bypassRLS,superuser)
 }
 return nil
}
