package repository

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

func roleRegressionPool(t *testing.T, envName string) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv(envName)
	if dsn == "" {
		t.Skipf("%s is not set; PostgreSQL role regression requires the CI role-specific DSNs", envName)
	}

		config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse %s: %v", envName, err)
	}
	requireTestDatabaseName(t, config.ConnConfig.Database)
	config.MaxConns = 2
	pool, err := pgxpool.NewWithConfig(context.Background(), config)
	if err != nil {
		t.Fatalf("create %s connection pool: %v", envName, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		t.Fatalf("connect using %s: %v", envName, err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// TestRuntimeRoleCannotAccessMigrationLedgerAndKeepsApplicationCRUD exercises
// the actual PostgreSQL ACLs using separate runtime, migrator and bootstrap
// connections. The CI job provisions the roles and applies all migrations
// before running Go integration tests.
func TestRuntimeRoleCannotAccessMigrationLedgerAndKeepsApplicationCRUD(t *testing.T) {
	adminPool := roleRegressionPool(t, "TEST_DATABASE_URL")
	runtimePool := roleRegressionPool(t, "RUNTIME_DATABASE_URL")
	migratorPool := roleRegressionPool(t, "MIGRATIONS_DATABASE_URL")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	var ledgerOwner string
	if err := adminPool.QueryRow(ctx, `
		SELECT pg_get_userbyid(relowner)
		FROM pg_class
		WHERE oid = 'public.schema_migrations'::regclass
	`).Scan(&ledgerOwner); err != nil {
		t.Fatalf("read schema_migrations owner: %v", err)
	}
	if ledgerOwner != "bible_migrator" {
		t.Fatalf("schema_migrations owner = %q, want bible_migrator", ledgerOwner)
	}

	var ledgerPrivilegesRevoked bool
	if err := runtimePool.QueryRow(ctx, `
		SELECT
		    NOT has_table_privilege(current_user, 'public.schema_migrations', 'SELECT')
		AND NOT has_table_privilege(current_user, 'public.schema_migrations', 'INSERT')
		AND NOT has_table_privilege(current_user, 'public.schema_migrations', 'UPDATE')
		AND NOT has_table_privilege(current_user, 'public.schema_migrations', 'DELETE')
		AND NOT has_table_privilege(current_user, 'public.schema_migrations', 'TRUNCATE')
		AND NOT has_table_privilege(current_user, 'public.schema_migrations', 'REFERENCES')
		AND NOT has_table_privilege(current_user, 'public.schema_migrations', 'TRIGGER')
		AND NOT has_table_privilege(current_user, 'public.schema_migrations', 'MAINTAIN')
		AND NOT has_any_column_privilege(current_user, 'public.schema_migrations', 'SELECT')
		AND NOT has_any_column_privilege(current_user, 'public.schema_migrations', 'INSERT')
		AND NOT has_any_column_privilege(current_user, 'public.schema_migrations', 'UPDATE')
		AND NOT has_any_column_privilege(current_user, 'public.schema_migrations', 'REFERENCES')
	`).Scan(&ledgerPrivilegesRevoked); err != nil {
		t.Fatalf("inspect runtime privileges on schema_migrations: %v", err)
	}
	if !ledgerPrivilegesRevoked {
		t.Fatal("bible_runtime still has table-level or column-level privileges on schema_migrations")
	}

	for _, attempt := range []struct {
		name  string
		query string
	}{
		{name: "SELECT", query: "SELECT * FROM public.schema_migrations"},
		{name: "INSERT", query: "INSERT INTO public.schema_migrations (version, dirty) VALUES (9223372036854775807, FALSE)"},
		{name: "UPDATE", query: "UPDATE public.schema_migrations SET dirty = TRUE WHERE version = -1"},
		{name: "DELETE", query: "DELETE FROM public.schema_migrations WHERE version = -1"},
	} {
		t.Run("runtime_denied_"+attempt.name, func(t *testing.T) {
			_, err := runtimePool.Exec(ctx, attempt.query)
			if err == nil {
				if attempt.name == "INSERT" {
					_, _ = migratorPool.Exec(ctx, "DELETE FROM public.schema_migrations WHERE version = 9223372036854775807")
				}
				t.Fatalf("bible_runtime unexpectedly executed %s on schema_migrations", attempt.name)
			}
			var postgresError *pgconn.PgError
			if !errors.As(err, &postgresError) || postgresError.Code != "42501" {
				t.Fatalf("%s failed with %v, want PostgreSQL insufficient_privilege (42501)", attempt.name, err)
			}
		})
	}

	// A future table created by the migration role must still inherit runtime
	// CRUD and sequence USAGE. The generated name contains only safe SQL digits
	// and underscores, so it can be used in the DDL below.
	tableName := fmt.Sprintf("runtime_acl_regression_%d", time.Now().UnixNano())
	qualifiedTable := "public." + tableName
	qualifiedSequence := "public." + tableName + "_id_seq"
	if _, err := migratorPool.Exec(ctx, fmt.Sprintf(`
		CREATE TABLE %s (
			id BIGSERIAL PRIMARY KEY,
			value TEXT NOT NULL
		)
	`, qualifiedTable)); err != nil {
		t.Fatalf("create ordinary table as bible_migrator: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		if _, err := migratorPool.Exec(cleanupCtx, "DROP TABLE IF EXISTS "+qualifiedTable); err != nil {
			t.Errorf("drop ordinary role-regression table: %v", err)
		}
	})

	var ordinaryTableOwner string
	if err := adminPool.QueryRow(ctx, `
		SELECT pg_get_userbyid(relowner) FROM pg_class WHERE oid = $1::regclass
	`, qualifiedTable).Scan(&ordinaryTableOwner); err != nil {
		t.Fatalf("read ordinary table owner: %v", err)
	}
	if ordinaryTableOwner != "bible_migrator" {
		t.Fatalf("ordinary table owner = %q, want bible_migrator", ordinaryTableOwner)
	}

	var runtimeCRUDAndSequenceUsage bool
	if err := runtimePool.QueryRow(ctx, `
		SELECT
		    has_table_privilege(current_user, $1::regclass, 'SELECT')
		AND has_table_privilege(current_user, $1::regclass, 'INSERT')
		AND has_table_privilege(current_user, $1::regclass, 'UPDATE')
		AND has_table_privilege(current_user, $1::regclass, 'DELETE')
		AND has_sequence_privilege(current_user, $2::regclass, 'USAGE')
	`, qualifiedTable, qualifiedSequence).Scan(&runtimeCRUDAndSequenceUsage); err != nil {
		t.Fatalf("inspect runtime defaults on ordinary table: %v", err)
	}
	if !runtimeCRUDAndSequenceUsage {
		t.Fatal("bible_runtime did not inherit CRUD and sequence USAGE on a new ordinary table")
	}

	var insertedID int64
	if err := runtimePool.QueryRow(ctx, "INSERT INTO "+qualifiedTable+" (value) VALUES ('before') RETURNING id").Scan(&insertedID); err != nil {
		t.Fatalf("runtime INSERT on ordinary table: %v", err)
	}
	if _, err := runtimePool.Exec(ctx, "UPDATE "+qualifiedTable+" SET value = 'after' WHERE id = $1", insertedID); err != nil {
		t.Fatalf("runtime UPDATE on ordinary table: %v", err)
	}
	var value string
	if err := runtimePool.QueryRow(ctx, "SELECT value FROM "+qualifiedTable+" WHERE id = $1", insertedID).Scan(&value); err != nil {
		t.Fatalf("runtime SELECT on ordinary table: %v", err)
	}
	if value != "after" {
		t.Fatalf("ordinary table value = %q, want after", value)
	}
	if _, err := runtimePool.Exec(ctx, "DELETE FROM "+qualifiedTable+" WHERE id = $1", insertedID); err != nil {
		t.Fatalf("runtime DELETE on ordinary table: %v", err)
	}
}
