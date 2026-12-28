package postgres

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Quantum103/Tele_arch/db/migrate/catalog"
	"github.com/jackc/pgx/v5"
)

const createHistoryTableSQL = `
CREATE TABLE public.tele_arch_schema_migrations (
    version BIGINT PRIMARY KEY CHECK (version > 0),
    name TEXT NOT NULL,
    checksum CHAR(64) NOT NULL CHECK (checksum ~ '^[0-9a-f]{64}$'),
    applied_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    execution_duration_ns BIGINT NOT NULL CHECK (execution_duration_ns >= 0)
)`

type historyTableInfo struct {
	exists bool
	oid    int64
}

func (r *Runner) ensureHistoryTable(ctx context.Context) error {
	info, err := r.inspectHistoryTable(ctx)
	if err != nil {
		return err
	}
	if !info.exists {
		if _, err := r.conn.Exec(ctx, createHistoryTableSQL); err != nil {
			return fmt.Errorf("create migration history table: %w", err)
		}
		info, err = r.inspectHistoryTable(ctx)
		if err != nil {
			return err
		}
		if !info.exists {
			return fmt.Errorf("%w: history table creation did not produce the expected relation", ErrIncompatibleHistorySchema)
		}
	}
	return r.validateHistoryTable(ctx, info)
}

func (r *Runner) inspectHistoryTable(ctx context.Context) (historyTableInfo, error) {
	var info historyTableInfo
	err := r.conn.QueryRow(ctx, `
		SELECT rel.oid::bigint
		FROM pg_catalog.pg_class AS rel
		JOIN pg_catalog.pg_namespace AS nsp ON nsp.oid = rel.relnamespace
		WHERE nsp.nspname = $1 AND rel.relname = $2
	`, historySchema, historyTable).Scan(&info.oid)
	if errors.Is(err, pgx.ErrNoRows) {
		return historyTableInfo{}, nil
	}
	if err != nil {
		return historyTableInfo{}, fmt.Errorf("inspect migration history relation: %w", err)
	}
	info.exists = true
	return info, nil
}

func (r *Runner) validateHistoryTable(ctx context.Context, info historyTableInfo) error {
	var owner, relkind string
	var rowSecurity, forceRowSecurity bool
	if err := r.conn.QueryRow(ctx, `
		SELECT pg_catalog.pg_get_userbyid(rel.relowner), rel.relkind,
		       rel.relrowsecurity, rel.relforcerowsecurity
		FROM pg_catalog.pg_class AS rel
		WHERE rel.oid = $1::oid
	`, info.oid).Scan(&owner, &relkind, &rowSecurity, &forceRowSecurity); err != nil {
		return fmt.Errorf("read migration history ownership: %w", err)
	}
	if owner != r.cfg.ExpectedRole {
		return fmt.Errorf("%w: history table must be owned by the migration role", ErrHistoryOwnershipMismatch)
	}
	if relkind != "r" {
		return fmt.Errorf("%w: history relation must be an ordinary table", ErrIncompatibleHistorySchema)
	}
	if rowSecurity || forceRowSecurity {
		return fmt.Errorf("%w: row-level security is not supported on the migration history table", ErrIncompatibleHistorySchema)
	}
	var hasUserTriggers, hasUserRules bool
	if err := r.conn.QueryRow(ctx, `
		SELECT EXISTS (
		    SELECT 1 FROM pg_catalog.pg_trigger
		    WHERE tgrelid = $1::oid AND NOT tgisinternal
		)
	`, info.oid).Scan(&hasUserTriggers); err != nil {
		return fmt.Errorf("inspect migration history triggers: %w", err)
	}
	if err := r.conn.QueryRow(ctx, `
		SELECT EXISTS (
		    SELECT 1 FROM pg_catalog.pg_rewrite
		    WHERE ev_class = $1::oid AND rulename <> '_RETURN'
		)
	`, info.oid).Scan(&hasUserRules); err != nil {
		return fmt.Errorf("inspect migration history rewrite rules: %w", err)
	}
	if hasUserTriggers || hasUserRules {
		return fmt.Errorf("%w: custom triggers or rewrite rules are not supported on the migration history table", ErrIncompatibleHistorySchema)
	}

	type columnSpec struct {
		name        string
		typeName    string
		notNull     bool
		hasDefault  bool
		isGenerated bool
		isIdentity  bool
	}
	rows, err := r.conn.Query(ctx, `
		SELECT att.attname,
		       pg_catalog.format_type(att.atttypid, att.atttypmod),
		       att.attnotnull,
		       att.atthasdef,
		       att.attgenerated <> '',
		       att.attidentity <> ''
		FROM pg_catalog.pg_attribute AS att
		WHERE att.attrelid = $1::oid
		  AND att.attnum > 0
		  AND NOT att.attisdropped
		ORDER BY att.attnum
	`, info.oid)
	if err != nil {
		return fmt.Errorf("inspect migration history columns: %w", err)
	}
	var columns []columnSpec
	for rows.Next() {
		var column columnSpec
		if err := rows.Scan(&column.name, &column.typeName, &column.notNull, &column.hasDefault, &column.isGenerated, &column.isIdentity); err != nil {
			rows.Close()
			return fmt.Errorf("read migration history column: %w", err)
		}
		columns = append(columns, column)
	}
	rowsErr := rows.Err()
	rows.Close()
	if rowsErr != nil {
		return fmt.Errorf("iterate migration history columns: %w", rowsErr)
	}
	expected := []columnSpec{
		{name: "version", typeName: "bigint", notNull: true},
		{name: "name", typeName: "text", notNull: true},
		{name: "checksum", typeName: "character(64)", notNull: true},
		{name: "applied_at", typeName: "timestamp with time zone", notNull: true, hasDefault: true},
		{name: "execution_duration_ns", typeName: "bigint", notNull: true},
	}
	if len(columns) != len(expected) {
		return fmt.Errorf("%w: expected exactly five history columns", ErrIncompatibleHistorySchema)
	}
	for i := range expected {
		got, want := columns[i], expected[i]
		if got.name != want.name || got.typeName != want.typeName || !got.notNull || (want.hasDefault && !got.hasDefault) || got.isGenerated || got.isIdentity {
			return fmt.Errorf("%w: history column %q has an incompatible definition", ErrIncompatibleHistorySchema, want.name)
		}
	}
	var timestampDefault string
	if err := r.conn.QueryRow(ctx, `
		SELECT pg_catalog.pg_get_expr(def.adbin, def.adrelid)
		FROM pg_catalog.pg_attrdef AS def
		JOIN pg_catalog.pg_attribute AS att
		  ON att.attrelid = def.adrelid AND att.attnum = def.adnum
		WHERE def.adrelid = $1::oid AND att.attname = 'applied_at'
	`, info.oid).Scan(&timestampDefault); err != nil {
		return fmt.Errorf("%w: applied_at must have a PostgreSQL-generated timestamp default: %w", ErrIncompatibleHistorySchema, err)
	}
	timestampDefault = strings.ToLower(strings.ReplaceAll(timestampDefault, " ", ""))
	if !strings.Contains(timestampDefault, "clock_timestamp()") &&
		!strings.Contains(timestampDefault, "statement_timestamp()") &&
		!strings.Contains(timestampDefault, "transaction_timestamp()") &&
		!strings.Contains(timestampDefault, "now()") &&
		!strings.Contains(timestampDefault, "current_timestamp") {
		return fmt.Errorf("%w: applied_at default is not a database clock expression", ErrIncompatibleHistorySchema)
	}

	constraintRows, err := r.conn.Query(ctx, `
		SELECT con.contype::text, pg_catalog.pg_get_constraintdef(con.oid), con.convalidated
		FROM pg_catalog.pg_constraint AS con
		WHERE con.conrelid = $1::oid
	`, info.oid)
	if err != nil {
		return fmt.Errorf("inspect migration history constraints: %w", err)
	}
	var hasPrimaryKey, hasPositiveVersion, hasNonnegativeDuration, hasChecksumFormat bool
	for constraintRows.Next() {
		var kind, definition string
		var validated bool
		if err := constraintRows.Scan(&kind, &definition, &validated); err != nil {
			constraintRows.Close()
			return fmt.Errorf("read migration history constraint: %w", err)
		}
		normalized := normalizeConstraint(definition)
		switch kind {
		case "p":
			hasPrimaryKey = validated && normalized == "primarykeyversion"
		case "c":
			if !validated {
				continue
			}
			switch {
			case normalized == "checkversion>0" || normalized == "check0<version":
				hasPositiveVersion = true
			case normalized == "checkexecution_duration_ns>=0" || normalized == "check0<=execution_duration_ns":
				hasNonnegativeDuration = true
			case strings.Contains(normalized, "checksum~") && strings.Contains(normalized, "^[0-9a-f]{64}$"):
				hasChecksumFormat = true
			}
		}
	}
	constraintsErr := constraintRows.Err()
	constraintRows.Close()
	if constraintsErr != nil {
		return fmt.Errorf("iterate migration history constraints: %w", constraintsErr)
	}
	if !hasPrimaryKey || !hasPositiveVersion || !hasNonnegativeDuration || !hasChecksumFormat {
		return fmt.Errorf("%w: required primary key and integrity checks are missing", ErrIncompatibleHistorySchema)
	}
	return nil
}

func normalizeConstraint(definition string) string {
	definition = strings.ToLower(definition)
	definition = strings.ReplaceAll(definition, " ", "")
	definition = strings.ReplaceAll(definition, "\n", "")
	definition = strings.ReplaceAll(definition, "\t", "")
	definition = strings.ReplaceAll(definition, "(", "")
	definition = strings.ReplaceAll(definition, ")", "")
	definition = strings.ReplaceAll(definition, `"`, "")
	return definition
}

func (r *Runner) readHistory(ctx context.Context) ([]catalog.AppliedMigration, error) {
	rows, err := r.conn.Query(ctx, `
		SELECT version, name, rtrim(checksum::text), applied_at, execution_duration_ns
		FROM public.tele_arch_schema_migrations
		ORDER BY version
	`)
	if err != nil {
		return nil, fmt.Errorf("read migration history: %w", err)
	}
	defer rows.Close()

	var applied []catalog.AppliedMigration
	for rows.Next() {
		var record catalog.AppliedMigration
		var durationNS int64
		if err := rows.Scan(&record.Version, &record.Name, &record.Checksum, &record.AppliedAt, &durationNS); err != nil {
			return nil, fmt.Errorf("scan migration history: %w", err)
		}
		if durationNS < 0 {
			return nil, fmt.Errorf("%w: negative execution duration in history", ErrHistoryConsistency)
		}
		record.ExecutionDuration = time.Duration(durationNS)
		applied = append(applied, record)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate migration history: %w", err)
	}
	return applied, nil
}

// validateHistoryConsistency is intentionally private and isolated. Once B1
// is integrated, B3 can replace this adapter with catalog.ValidateHistory.
func validateHistoryConsistency(migrations []catalog.Migration, applied []catalog.AppliedMigration) error {
	byVersion := make(map[int64]catalog.Migration, len(migrations))
	for _, migration := range migrations {
		if _, exists := byVersion[migration.Version]; exists {
			return fmt.Errorf("%w: %w: version %d", ErrHistoryConsistency, catalog.ErrDuplicateVersion, migration.Version)
		}
		byVersion[migration.Version] = migration
	}
	seenApplied := make(map[int64]struct{}, len(applied))
	for _, record := range applied {
		if _, exists := seenApplied[record.Version]; exists {
			return fmt.Errorf("%w: %w: version %d", ErrHistoryConsistency, catalog.ErrDuplicateAppliedVersion, record.Version)
		}
		seenApplied[record.Version] = struct{}{}
		migration, exists := byVersion[record.Version]
		if !exists {
			return fmt.Errorf("%w: %w: applied version %d is absent from the supplied catalog", ErrHistoryConsistency, catalog.ErrMissingMigration, record.Version)
		}
		if migration.Name != record.Name {
			return fmt.Errorf("%w: %w: applied version %d has a different name", ErrHistoryConsistency, catalog.ErrHistoryNameMismatch, record.Version)
		}
		if migration.Checksum != record.Checksum {
			return fmt.Errorf("%w: %w: applied version %d has a different checksum", ErrHistoryConsistency, catalog.ErrChecksumMismatch, record.Version)
		}
	}
	return nil
}

// calculateMigrationStatus is the private B1 compatibility adapter. It mirrors
// catalog.CalculateStatus without taking ownership of catalog parsing or hashes.
func calculateMigrationStatus(migrations []catalog.Migration, applied []catalog.AppliedMigration) ([]catalog.MigrationStatus, error) {
	if err := validateHistoryConsistency(migrations, applied); err != nil {
		return nil, err
	}
	appliedByVersion := make(map[int64]catalog.AppliedMigration, len(applied))
	for _, record := range applied {
		appliedByVersion[record.Version] = record
	}
	ordered := append([]catalog.Migration(nil), migrations...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].Version < ordered[j].Version })
	statuses := make([]catalog.MigrationStatus, 0, len(ordered))
	for _, migration := range ordered {
		status := catalog.MigrationStatus{Migration: migration}
		if record, ok := appliedByVersion[migration.Version]; ok {
			appliedAt := record.AppliedAt
			status.Applied = true
			status.AppliedAt = &appliedAt
			status.ExecutionDuration = record.ExecutionDuration
		}
		statuses = append(statuses, status)
	}
	return statuses, nil
}
