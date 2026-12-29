package repository

import (
	"context"
	"encoding/hex"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// ValidateStaffAuthorizationCommand rejects reuse of a durable idempotency key
// for a different actor/target/operation/role tuple before remote Auth lookups.
func (r *StaffManagementRepository) ValidateStaffAuthorizationCommand(
	ctx context.Context,
	idempotencyKey string,
	actorID, targetID int64,
	operation, roleCode string,
) error {
	key := strings.ToLower(strings.TrimSpace(idempotencyKey))
	if r == nil || r.pool == nil || len(key) != 64 || actorID <= 0 ||
		targetID <= 0 || actorID == targetID ||
		(operation != "grant" && operation != "revoke") ||
		(roleCode != "administrator" && roleCode != "curator") {
		return ErrInvalidInput
	}
	if _, err := hex.DecodeString(key); err != nil {
		return ErrInvalidInput
	}

	ctx = withUserServiceRLSContext(ctx)
	var storedActorID, storedTargetID int64
	var storedOperation, storedRoleCode string
	err := r.pool.QueryRow(ctx, `
		SELECT actor_staff_id, target_staff_id, operation, role_code
		  FROM "user".staff_authorization_commands
		 WHERE idempotency_key = $1
	`, key).Scan(&storedActorID, &storedTargetID, &storedOperation, &storedRoleCode)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return mapDatabaseError("validate User authorization command identity", err)
	}
	if storedActorID != actorID || storedTargetID != targetID ||
		storedOperation != operation || storedRoleCode != roleCode {
		return ErrConflict
	}
	return nil
}

// ReserveStaffAuthorizationCommand durably binds a public idempotency key to
// one actor/target/operation/role tuple and the target's first observed Auth
// revision. A retry ignores a newer observed revision and reuses the original.
func (r *StaffManagementRepository) ReserveStaffAuthorizationCommand(
	ctx context.Context,
	idempotencyKey string,
	actorID, targetID int64,
	operation, roleCode string,
	observedTargetRevision int64,
) (int64, error) {
	key := strings.ToLower(strings.TrimSpace(idempotencyKey))
	if r == nil || r.pool == nil || len(key) != 64 || actorID <= 0 ||
		targetID <= 0 || actorID == targetID ||
		(operation != "grant" && operation != "revoke") ||
		(roleCode != "administrator" && roleCode != "curator") ||
		observedTargetRevision <= 0 {
		return 0, ErrInvalidInput
	}
	if _, err := hex.DecodeString(key); err != nil {
		return 0, ErrInvalidInput
	}

	// This repository method is a trusted service operation invoked only after
	// the service validated the actor with Auth and fetched the target snapshot.
	ctx = withUserServiceRLSContext(ctx)
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return 0, mapDatabaseError("begin User authorization command reservation", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `
		INSERT INTO "user".staff_authorization_commands (
			idempotency_key, actor_staff_id, target_staff_id, operation,
			role_code, expected_authorization_revision
		) VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (idempotency_key) DO NOTHING
	`, key, actorID, targetID, operation, roleCode, observedTargetRevision); err != nil {
		return 0, mapDatabaseError("reserve User authorization command", err)
	}

	var storedActorID, storedTargetID, expectedRevision int64
	var storedOperation, storedRoleCode string
	if err := tx.QueryRow(ctx, `
		SELECT actor_staff_id, target_staff_id, operation, role_code,
		       expected_authorization_revision
		  FROM "user".staff_authorization_commands
		 WHERE idempotency_key = $1
		 FOR UPDATE
	`, key).Scan(
		&storedActorID, &storedTargetID, &storedOperation, &storedRoleCode,
		&expectedRevision,
	); err != nil {
		return 0, mapDatabaseError("read reserved User authorization command", err)
	}
	if storedActorID != actorID || storedTargetID != targetID ||
		storedOperation != operation || storedRoleCode != roleCode {
		return 0, ErrConflict
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, mapDatabaseError("commit User authorization command reservation", err)
	}
	return expectedRevision, nil
}

// CompleteStaffAuthorizationCommand records the returned Auth revision only
// after User has refreshed its local projection. Replays of an already
// completed command are intentionally a no-op.
func (r *StaffManagementRepository) CompleteStaffAuthorizationCommand(
	ctx context.Context,
	idempotencyKey string,
	resultingRevision int64,
) error {
	key := strings.ToLower(strings.TrimSpace(idempotencyKey))
	if r == nil || r.pool == nil || len(key) != 64 || resultingRevision <= 0 {
		return ErrInvalidInput
	}
	if _, err := hex.DecodeString(key); err != nil {
		return ErrInvalidInput
	}

	ctx = withUserServiceRLSContext(ctx)
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return mapDatabaseError("begin User authorization command completion", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var expectedRevision int64
	var completed bool
	var storedResultRevision pgtype.Int8
	if err := tx.QueryRow(ctx, `
		SELECT expected_authorization_revision,
		       completed_at IS NOT NULL,
		       resulting_authorization_revision
		  FROM "user".staff_authorization_commands
		 WHERE idempotency_key = $1
		 FOR UPDATE
	`, key).Scan(&expectedRevision, &completed, &storedResultRevision); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return mapDatabaseError("read User authorization command completion", err)
	}
	resultRevisionDelta := resultingRevision - expectedRevision
	if resultRevisionDelta < 0 || resultRevisionDelta > 1 {
		return ErrConflict
	}
	if completed {
		// Idempotent completion is valid only for the exact result already
		// committed. A different revision for the same key is a conflict,
		// never a silent no-op.
		if !storedResultRevision.Valid || storedResultRevision.Int64 != resultingRevision {
			return ErrConflict
		}
	} else {
		if storedResultRevision.Valid {
			return ErrConflict
		}
		if _, err := tx.Exec(ctx, `
			UPDATE "user".staff_authorization_commands
			   SET resulting_authorization_revision = $2,
			       completed_at = clock_timestamp()
			 WHERE idempotency_key = $1
			   AND completed_at IS NULL
		`, key, resultingRevision); err != nil {
			return mapDatabaseError("complete User authorization command", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return mapDatabaseError("commit User authorization command completion", err)
	}
	return nil
}
