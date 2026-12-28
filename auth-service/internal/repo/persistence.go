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

type unavailablePool struct{ cause error }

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
func (p unavailablePool) Ping(context.Context) error { return p.unavailable() }

type unavailableRow struct{ err error }

func (r unavailableRow) Scan(...any) error { return r.err }

// CheckReady verifies the Auth schema, schema version, exact database identity,
// least-privilege grants, and the absence of accidental cross-service access.
// Auth tables intentionally do not use actor RLS: login must resolve credentials
// before an actor exists, and administrative Auth operations span staff accounts.
// Isolation is provided by the dedicated auth_runtime role and owner schema.
func (r *StaffAuthRepository) CheckReady(ctx context.Context) error {
	if r == nil || r.pool == nil {
		return ErrDatabaseUnavailable
	}
	if err := r.pool.Ping(ctx); err != nil {
		return fmt.Errorf("ping authentication PostgreSQL: %w", err)
	}

	var currentRole, sessionRole, databaseName, searchPath string
	var bypassRLS, superuser bool
	if err := r.pool.QueryRow(ctx, `
		SELECT current_user,
		       session_user,
		       current_database(),
		       current_setting('search_path'),
		       role.rolbypassrls,
		       role.rolsuper
		FROM pg_catalog.pg_roles AS role
		WHERE role.rolname = current_user
	`).Scan(&currentRole, &sessionRole, &databaseName, &searchPath, &bypassRLS, &superuser); err != nil {
		return fmt.Errorf("inspect authentication PostgreSQL identity: %w", err)
	}
	if currentRole != "auth_runtime" || sessionRole != "auth_runtime" ||
		databaseName != "tele_arch" || searchPath != "pg_catalog, auth" || bypassRLS || superuser {
		return fmt.Errorf(
			"unsafe Auth PostgreSQL identity (current_user=%q session_user=%q database=%q search_path=%q bypassrls=%t superuser=%t)",
			currentRole, sessionRole, databaseName, searchPath, bypassRLS, superuser,
		)
	}

	var schemaVersion int
	if err := r.pool.QueryRow(ctx, `
		SELECT version FROM auth.schema_version WHERE singleton = TRUE
	`).Scan(&schemaVersion); err != nil {
		return fmt.Errorf("read Auth schema version: %w", err)
	}
	if schemaVersion != 2 {
		return fmt.Errorf("unsupported Auth schema version %d (expected 2)", schemaVersion)
	}

	var schemaReady bool
	if err := r.pool.QueryRow(ctx, `
		SELECT
			to_regclass('auth.staff_auth_accounts') IS NOT NULL
			AND to_regclass('auth.staff_roles') IS NOT NULL
			AND to_regclass('auth.staff_permissions') IS NOT NULL
			AND to_regclass('auth.staff_role_permissions') IS NOT NULL
			AND to_regclass('auth.staff_role_assignments') IS NOT NULL
			AND to_regclass('auth.authorization_commands') IS NOT NULL
			AND to_regclass('auth.staff_sessions') IS NOT NULL
			AND to_regclass('auth.staff_mfa_challenges') IS NOT NULL
			AND to_regclass('auth.staff_mfa_recovery_codes') IS NOT NULL
			AND to_regclass('auth.staff_mfa_device_rotations') IS NOT NULL
			AND to_regclass('auth.security_events') IS NOT NULL
			AND to_regclass('auth.audit_outbox') IS NOT NULL
			AND to_regprocedure('auth.enqueue_security_event()') IS NOT NULL
			AND EXISTS (
				SELECT 1
				FROM pg_catalog.pg_trigger AS trigger_row
				WHERE trigger_row.tgrelid = 'auth.security_events'::regclass
				  AND trigger_row.tgname = 'auth_security_event_outbox'
				  AND NOT trigger_row.tgisinternal
			)
	`).Scan(&schemaReady); err != nil {
		return fmt.Errorf("inspect Auth PostgreSQL objects: %w", err)
	}
	if !schemaReady {
		return errors.New("required Auth schema objects are not installed")
	}

	var rlsReady bool
	if err := r.pool.QueryRow(ctx, `
		SELECT NOT EXISTS (
			SELECT 1
			FROM pg_catalog.pg_class AS relation
			JOIN pg_catalog.pg_namespace AS namespace ON namespace.oid = relation.relnamespace
			WHERE namespace.nspname = 'auth'
			  AND relation.relkind IN ('r', 'p')
			  AND (relation.relrowsecurity OR relation.relforcerowsecurity)
		)
	`).Scan(&rlsReady); err != nil {
		return fmt.Errorf("inspect Auth row-security configuration: %w", err)
	}
	if !rlsReady {
		return errors.New("Auth schema has unexpected row-level security; review the Auth access model")
	}

	var privilegesReady bool
	if err := r.pool.QueryRow(ctx, `
		SELECT
			has_schema_privilege('auth_runtime', 'auth', 'USAGE')
			AND NOT has_schema_privilege('auth_runtime', 'auth', 'CREATE')
			AND NOT has_schema_privilege('auth_runtime', 'public', 'CREATE')
			AND NOT has_schema_privilege('auth_runtime', 'user', 'USAGE')
			AND NOT has_schema_privilege('auth_runtime', 'lessons', 'USAGE')
			AND has_table_privilege('auth_runtime', 'auth.schema_version', 'SELECT')
			AND has_table_privilege('auth_runtime', 'auth.staff_auth_accounts', 'SELECT')
			AND has_table_privilege('auth_runtime', 'auth.staff_auth_accounts', 'INSERT')
			AND has_table_privilege('auth_runtime', 'auth.staff_auth_accounts', 'UPDATE')
			AND NOT has_table_privilege('auth_runtime', 'auth.staff_auth_accounts', 'DELETE')
			AND has_table_privilege('auth_runtime', 'auth.staff_roles', 'SELECT')
			AND NOT has_table_privilege('auth_runtime', 'auth.staff_roles', 'INSERT')
			AND NOT has_table_privilege('auth_runtime', 'auth.staff_roles', 'UPDATE')
			AND NOT has_table_privilege('auth_runtime', 'auth.staff_roles', 'DELETE')
			AND has_table_privilege('auth_runtime', 'auth.staff_permissions', 'SELECT')
			AND NOT has_table_privilege('auth_runtime', 'auth.staff_permissions', 'INSERT')
			AND NOT has_table_privilege('auth_runtime', 'auth.staff_permissions', 'UPDATE')
			AND NOT has_table_privilege('auth_runtime', 'auth.staff_permissions', 'DELETE')
			AND has_table_privilege('auth_runtime', 'auth.staff_role_permissions', 'SELECT')
			AND NOT has_table_privilege('auth_runtime', 'auth.staff_role_permissions', 'INSERT')
			AND NOT has_table_privilege('auth_runtime', 'auth.staff_role_permissions', 'UPDATE')
			AND NOT has_table_privilege('auth_runtime', 'auth.staff_role_permissions', 'DELETE')
			AND has_table_privilege('auth_runtime', 'auth.staff_role_assignments', 'SELECT')
			AND has_table_privilege('auth_runtime', 'auth.staff_role_assignments', 'INSERT')
			AND has_table_privilege('auth_runtime', 'auth.staff_role_assignments', 'UPDATE')
			AND has_table_privilege('auth_runtime', 'auth.authorization_commands', 'SELECT')
			AND has_table_privilege('auth_runtime', 'auth.authorization_commands', 'INSERT')
			AND has_table_privilege('auth_runtime', 'auth.authorization_commands', 'UPDATE')
			AND has_table_privilege('auth_runtime', 'auth.staff_sessions', 'SELECT')
			AND has_table_privilege('auth_runtime', 'auth.staff_sessions', 'INSERT')
			AND has_table_privilege('auth_runtime', 'auth.staff_sessions', 'UPDATE')
			AND has_table_privilege('auth_runtime', 'auth.staff_mfa_challenges', 'SELECT')
			AND has_table_privilege('auth_runtime', 'auth.staff_mfa_challenges', 'INSERT')
			AND has_table_privilege('auth_runtime', 'auth.staff_mfa_challenges', 'UPDATE')
			AND has_table_privilege('auth_runtime', 'auth.staff_mfa_challenges', 'DELETE')
			AND has_table_privilege('auth_runtime', 'auth.staff_mfa_recovery_codes', 'SELECT')
			AND has_table_privilege('auth_runtime', 'auth.staff_mfa_recovery_codes', 'INSERT')
			AND has_table_privilege('auth_runtime', 'auth.staff_mfa_recovery_codes', 'DELETE')
			AND has_table_privilege('auth_runtime', 'auth.staff_mfa_device_rotations', 'SELECT')
			AND has_table_privilege('auth_runtime', 'auth.staff_mfa_device_rotations', 'INSERT')
			AND has_table_privilege('auth_runtime', 'auth.staff_mfa_device_rotations', 'UPDATE')
			AND has_table_privilege('auth_runtime', 'auth.security_events', 'SELECT')
			AND has_table_privilege('auth_runtime', 'auth.security_events', 'INSERT')
			AND NOT has_table_privilege('auth_runtime', 'auth.security_events', 'UPDATE')
			AND NOT has_table_privilege('auth_runtime', 'auth.security_events', 'DELETE')
			AND NOT has_table_privilege('auth_runtime', 'auth.audit_outbox', 'SELECT')
			AND NOT has_table_privilege('auth_runtime', 'auth.audit_outbox', 'INSERT')
			AND NOT has_table_privilege('auth_runtime', 'auth.audit_outbox', 'UPDATE')
			AND NOT has_table_privilege('auth_runtime', 'auth.audit_outbox', 'DELETE')
			AND NOT has_table_privilege('auth_runtime', 'platform.security_context_keys', 'SELECT')
			AND NOT has_table_privilege('auth_runtime', 'platform.audit_events', 'SELECT')
			AND NOT has_table_privilege('auth_runtime', 'platform.audit_events', 'INSERT')
			AND NOT has_table_privilege('auth_runtime', 'platform.audit_events', 'UPDATE')
			AND NOT has_table_privilege('auth_runtime', 'platform.audit_events', 'DELETE')
			AND NOT EXISTS (
				SELECT 1
				FROM pg_catalog.pg_class AS legacy_relation
				JOIN pg_catalog.pg_namespace AS legacy_schema
				  ON legacy_schema.oid = legacy_relation.relnamespace
				WHERE legacy_schema.nspname = 'public'
				  AND legacy_relation.relname = ANY(ARRAY[
					'staff_accounts', 'staff_roles', 'staff_role_assignments',
					'staff_sessions', 'staff_mfa_challenges',
					'staff_mfa_recovery_codes', 'staff_mfa_device_rotations',
					'audit_events'
				  ]::text[])
				  AND legacy_relation.relkind IN ('r', 'p', 'v', 'm')
				  AND (
					has_table_privilege('auth_runtime', legacy_relation.oid, 'SELECT')
					OR has_table_privilege('auth_runtime', legacy_relation.oid, 'INSERT')
					OR has_table_privilege('auth_runtime', legacy_relation.oid, 'UPDATE')
					OR has_table_privilege('auth_runtime', legacy_relation.oid, 'DELETE')
				  )
			)
			AND NOT has_table_privilege('auth_runtime', 'public.tele_arch_schema_migrations', 'SELECT')
			AND NOT has_table_privilege('auth_runtime', 'public.tele_arch_schema_migrations', 'INSERT')
			AND NOT has_table_privilege('auth_runtime', 'public.tele_arch_schema_migrations', 'UPDATE')
			AND NOT has_table_privilege('auth_runtime', 'public.tele_arch_schema_migrations', 'DELETE')
			AND has_sequence_privilege('auth_runtime', 'auth.staff_auth_accounts_id_seq', 'USAGE')
			AND has_sequence_privilege('auth_runtime', 'auth.staff_roles_id_seq', 'USAGE')
			AND has_sequence_privilege('auth_runtime', 'auth.staff_role_assignments_id_seq', 'USAGE')
			AND has_sequence_privilege('auth_runtime', 'auth.staff_sessions_id_seq', 'USAGE')
			AND has_sequence_privilege('auth_runtime', 'auth.staff_mfa_challenges_id_seq', 'USAGE')
			AND has_sequence_privilege('auth_runtime', 'auth.staff_mfa_recovery_codes_id_seq', 'USAGE')
			AND has_sequence_privilege('auth_runtime', 'auth.staff_mfa_device_rotations_id_seq', 'USAGE')
	`).Scan(&privilegesReady); err != nil {
		return fmt.Errorf("inspect Auth PostgreSQL privileges: %w", err)
	}
	if !privilegesReady {
		return errors.New("auth_runtime privileges do not match the Auth repository contract")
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
		case "40001", "40P01":
			return fmt.Errorf("%s: %w", operation, ErrConflict)
		}
	}
	return fmt.Errorf("%s: %w", operation, err)
}

var _ pgxDatabase = (*pgxpool.Pool)(nil)

func validateAuthRoleIdentity(currentRole string, bypassRLS, superuser bool) error {
	if currentRole != "auth_runtime" || bypassRLS || superuser {
		return fmt.Errorf(
			"authentication database must connect as auth_runtime with NOSUPERUSER and NOBYPASSRLS (current role %q, bypassrls=%t, superuser=%t)",
			currentRole, bypassRLS, superuser,
		)
	}
	return nil
}
