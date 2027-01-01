package repo

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/Quantum103/Tele_arch/auth-service/internal/domain"
	"github.com/jackc/pgx/v5"
)

var roleCodePattern = regexp.MustCompile("^[a-z][a-z0-9_]{0,62}$")

const staffAuthorizationMutationLockNamespace int32 = 1413827653
const staffAuthorizationMutationLockID int32 = 1

func lockStaffAuthorizationMutationTx(ctx context.Context, tx pgx.Tx) error {
	if _, err := tx.Exec(ctx, "SELECT pg_catalog.pg_advisory_xact_lock($1, $2)",
		staffAuthorizationMutationLockNamespace, staffAuthorizationMutationLockID); err != nil {
		return mapDatabaseError("serialize staff authorization mutation", err)
	}
	return nil
}

func (r *StaffAuthRepository) GetStaffAuthorizationSnapshot(
	ctx context.Context,
	staffID int64,
) (domain.StaffAuthorizationSnapshot, error) {
	if staffID <= 0 {
		return domain.StaffAuthorizationSnapshot{}, ErrInvalidInput
	}

	var snapshot domain.StaffAuthorizationSnapshot
	err := r.pool.QueryRow(ctx, `
		SELECT account.staff_id,
		       account.auth_status,
		       account.authorization_revision,
		       account.login_email,
		       ARRAY(
		           SELECT DISTINCT role.role_code
		             FROM auth.staff_role_assignments assignment
		             JOIN auth.staff_roles role ON role.id = assignment.role_id
		            WHERE assignment.staff_id = account.staff_id
		              AND assignment.revoked_at IS NULL
		            ORDER BY role.role_code
		       ),
		       ARRAY(
		           SELECT DISTINCT permission.permission_code
		             FROM auth.staff_role_assignments assignment
		             JOIN auth.staff_role_permissions role_permission
		               ON role_permission.role_id = assignment.role_id
		             JOIN auth.staff_permissions permission
		               ON permission.id = role_permission.permission_id
		            WHERE assignment.staff_id = account.staff_id
		              AND assignment.revoked_at IS NULL
		            ORDER BY permission.permission_code
		       )
		  FROM auth.staff_auth_accounts account
		 WHERE account.staff_id = $1
	`, staffID).Scan(
		&snapshot.StaffID,
		&snapshot.AccountStatus,
		&snapshot.AuthorizationRevision,
		&snapshot.LoginEmail,
		&snapshot.Roles,
		&snapshot.Permissions,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.StaffAuthorizationSnapshot{}, ErrNotFound
	}
	if err != nil {
		return domain.StaffAuthorizationSnapshot{}, mapDatabaseError("read staff authorization snapshot", err)
	}
	return snapshot, nil
}

func (r *StaffAuthRepository) ListStaffRoles(
	ctx context.Context,
) ([]domain.StaffRoleDefinition, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT role.role_code,
		       COALESCE(
		           array_agg(permission.permission_code ORDER BY permission.permission_code)
		               FILTER (WHERE permission.permission_code IS NOT NULL),
		           ARRAY[]::text[]
		       )
		  FROM auth.staff_roles role
		  LEFT JOIN auth.staff_role_permissions role_permission
		    ON role_permission.role_id = role.id
		  LEFT JOIN auth.staff_permissions permission
		    ON permission.id = role_permission.permission_id
		 GROUP BY role.id, role.role_code
		 ORDER BY role.role_code
	`)
	if err != nil {
		return nil, mapDatabaseError("list staff role catalog", err)
	}
	defer rows.Close()

	roles := make([]domain.StaffRoleDefinition, 0)
	for rows.Next() {
		var role domain.StaffRoleDefinition
		if err := rows.Scan(&role.Code, &role.Permissions); err != nil {
			return nil, mapDatabaseError("scan staff role catalog", err)
		}
		roles = append(roles, role)
	}
	if err := rows.Err(); err != nil {
		return nil, mapDatabaseError("iterate staff role catalog", err)
	}
	return roles, nil
}

func (r *StaffAuthRepository) GrantStaffRole(
	ctx context.Context,
	actorID, targetID int64,
	roleCode, commandID string,
	expectedRevision int64,
) (int64, error) {
	return r.changeStaffRole(ctx, actorID, targetID, roleCode, commandID, expectedRevision, "grant", "", "")
}

func (r *StaffAuthRepository) RevokeStaffRole(
	ctx context.Context,
	actorID, targetID int64,
	roleCode, commandID string,
	expectedRevision int64,
) (int64, error) {
	return r.changeStaffRole(ctx, actorID, targetID, roleCode, commandID, expectedRevision, "revoke", "", "")
}

func (r *StaffAuthRepository) GrantStaffRoleWithMetadata(
	ctx context.Context,
	actorID, targetID int64,
	roleCode, idempotencyKey, requestID, correlationID string,
	expectedRevision int64,
) (domain.StaffAuthorizationSnapshot, error) {
	return r.changeStaffRoleWithIdempotency(ctx, actorID, targetID, roleCode,
		idempotencyKey, requestID, correlationID, expectedRevision, "grant")
}

func (r *StaffAuthRepository) RevokeStaffRoleWithMetadata(
	ctx context.Context,
	actorID, targetID int64,
	roleCode, idempotencyKey, requestID, correlationID string,
	expectedRevision int64,
) (domain.StaffAuthorizationSnapshot, error) {
	return r.changeStaffRoleWithIdempotency(ctx, actorID, targetID, roleCode,
		idempotencyKey, requestID, correlationID, expectedRevision, "revoke")
}

func (r *StaffAuthRepository) changeStaffRoleWithIdempotency(
	ctx context.Context,
	actorID, targetID int64,
	roleCode, idempotencyKey, requestID, correlationID string,
	expectedRevision int64,
	operation string,
) (domain.StaffAuthorizationSnapshot, error) {
	commandID, err := authorizationCommandIDForIdempotencyKey(idempotencyKey)
	if err != nil || strings.TrimSpace(requestID) == "" || strings.TrimSpace(correlationID) == "" ||
		len(requestID) > 128 || len(correlationID) > 128 {
		return domain.StaffAuthorizationSnapshot{}, ErrInvalidInput
	}
	commandResultRevision, err := r.changeStaffRole(ctx, actorID, targetID, roleCode, commandID,
		expectedRevision, operation, requestID, correlationID)
	if err != nil {
		return domain.StaffAuthorizationSnapshot{}, err
	}
	snapshot, err := r.GetStaffAuthorizationSnapshot(ctx, targetID)
	if err != nil {
		return domain.StaffAuthorizationSnapshot{}, err
	}
	// The snapshot represents current authorization state; the command result
	// revision represents the immutable result of this idempotency key. They can
	// differ when a later command changed the target before an old key is replayed.
	snapshot.CommandResultingRevision = commandResultRevision
	return snapshot, nil
}

func authorizationCommandIDForIdempotencyKey(key string) (string, error) {
	if len(key) != 64 {
		return "", ErrInvalidInput
	}
	if _, err := hex.DecodeString(key); err != nil {
		return "", ErrInvalidInput
	}
	digest := sha256.Sum256([]byte("tele-arch/auth-staff-role/v1/" + strings.ToLower(key)))
	uuid := digest[:16]
	// Version 8 is the RFC 9562 custom UUID variant used for this SHA-256 mapping.
	uuid[6] = (uuid[6] & 0x0f) | 0x80
	uuid[8] = (uuid[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x",
		uuid[0:4], uuid[4:6], uuid[6:8], uuid[8:10], uuid[10:16]), nil
}

func (r *StaffAuthRepository) changeStaffRole(
	ctx context.Context,
	actorID, targetID int64,
	roleCode, commandID string,
	expectedRevision int64,
	operation, requestID, correlationID string,
) (int64, error) {
	roleCode = strings.TrimSpace(roleCode)
	commandID = strings.TrimSpace(commandID)
	if actorID <= 0 || targetID <= 0 || actorID == targetID ||
		!roleCodePattern.MatchString(roleCode) || len(commandID) != 36 ||
		expectedRevision <= 0 || (operation != "grant" && operation != "revoke") {
		return 0, ErrInvalidInput
	}

	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return 0, mapDatabaseError("begin staff role mutation", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := lockStaffAuthorizationMutationTx(ctx, tx); err != nil {
		return 0, err
	}

	var roleID int64
	if err := tx.QueryRow(ctx,
		"SELECT id FROM auth.staff_roles WHERE role_code = $1",
		roleCode,
	).Scan(&roleID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, ErrNotFound
		}
		return 0, mapDatabaseError("resolve staff role", err)
	}

	insert, err := tx.Exec(ctx, `
		INSERT INTO auth.authorization_commands (
			command_id, actor_staff_id, target_staff_id, role_id, operation, expected_revision
		)
		VALUES ($1::uuid, $2, $3, $4, $5, $6)
		ON CONFLICT (command_id) DO NOTHING
	`, commandID, actorID, targetID, roleID, operation, expectedRevision)
	if err != nil {
		return 0, mapDatabaseError("reserve authorization command", err)
	}
	if insert.RowsAffected() == 0 {
		var oldActorID, oldTargetID, oldRoleID, oldExpected int64
		var oldOperation string
		var resultingRevision *int64
		err := tx.QueryRow(ctx, `
			SELECT COALESCE(actor_staff_id, 0), target_staff_id, role_id,
			       operation, expected_revision, resulting_revision
			  FROM auth.authorization_commands
			 WHERE command_id = $1::uuid
		`, commandID).Scan(
			&oldActorID, &oldTargetID, &oldRoleID,
			&oldOperation, &oldExpected, &resultingRevision,
		)
		if err != nil {
			return 0, mapDatabaseError("read repeated authorization command", err)
		}
		if oldActorID != actorID || oldTargetID != targetID || oldRoleID != roleID ||
			oldOperation != operation || oldExpected != expectedRevision || resultingRevision == nil {
			return 0, ErrConflict
		}
		if err := tx.Commit(ctx); err != nil {
			return 0, mapDatabaseError("commit repeated authorization command", err)
		}
		return *resultingRevision, nil
	}

	// Lock the actor account and the exact active administrator assignment
	// while authorizing this command. A concurrent account disable or admin-role
	// revoke must serialize with the mutation, not race after a bare EXISTS read.
	var authorizedActorID int64
	actorErr := tx.QueryRow(ctx, `
		SELECT actor.staff_id
		  FROM auth.staff_auth_accounts actor
		  JOIN auth.staff_role_assignments assignment
		    ON assignment.staff_id = actor.staff_id
		   AND assignment.revoked_at IS NULL
		  JOIN auth.staff_roles role ON role.id = assignment.role_id
		 WHERE actor.staff_id = $1
		   AND actor.auth_status = 'active'
		   AND role.role_code = 'administrator'
		 FOR UPDATE OF actor, assignment
	`, actorID).Scan(&authorizedActorID)
	if errors.Is(actorErr, pgx.ErrNoRows) {
		return 0, domain.ErrForbidden
	}
	if actorErr != nil {
		return 0, mapDatabaseError("lock and authorize staff role mutation actor", actorErr)
	}

	var targetRevision int64
	var targetStatus string
	if err := tx.QueryRow(ctx, `
		SELECT authorization_revision, auth_status
		  FROM auth.staff_auth_accounts
		 WHERE staff_id = $1
		 FOR UPDATE
	`, targetID).Scan(&targetRevision, &targetStatus); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, ErrNotFound
		}
		return 0, mapDatabaseError("lock staff authorization target", err)
	}
	if targetRevision != expectedRevision {
		return 0, ErrConflict
	}

	var assignmentID int64
	assignmentErr := tx.QueryRow(ctx, `
		SELECT id
		  FROM auth.staff_role_assignments
		 WHERE staff_id = $1 AND role_id = $2 AND revoked_at IS NULL
		 FOR UPDATE
	`, targetID, roleID).Scan(&assignmentID)
	assignmentExists := assignmentErr == nil
	if assignmentErr != nil && !errors.Is(assignmentErr, pgx.ErrNoRows) {
		return 0, mapDatabaseError("read current staff role assignment", assignmentErr)
	}

	changed := false
	if operation == "grant" && !assignmentExists {
		if _, err := tx.Exec(ctx, `
			INSERT INTO auth.staff_role_assignments (
				staff_id, role_id, granted_by_staff_id, command_id
			)
			VALUES ($1, $2, $3, $4::uuid)
		`, targetID, roleID, actorID, commandID); err != nil {
			return 0, mapDatabaseError("grant staff role", err)
		}
		changed = true
	}

	if operation == "revoke" && assignmentExists {
		if roleCode == "administrator" && targetStatus == "active" {
			var activeAdmins int
			if err := tx.QueryRow(ctx, `
				SELECT count(*)
				  FROM auth.staff_role_assignments assignment
				  JOIN auth.staff_auth_accounts account
				    ON account.staff_id = assignment.staff_id
				 WHERE assignment.role_id = $1
				   AND assignment.revoked_at IS NULL
				   AND account.auth_status = 'active'
			`, roleID).Scan(&activeAdmins); err != nil {
				return 0, mapDatabaseError("count active administrators", err)
			}
			if activeAdmins <= 1 {
				return 0, domain.ErrInvalidState
			}
		}
		tag, err := tx.Exec(ctx, `
			UPDATE auth.staff_role_assignments
			   SET revoked_at = clock_timestamp()
			 WHERE id = $1 AND revoked_at IS NULL
		`, assignmentID)
		if err != nil {
			return 0, mapDatabaseError("revoke staff role", err)
		}
		changed = tag.RowsAffected() == 1
	}

	resultingRevision := targetRevision
	if changed {
		if err := tx.QueryRow(ctx, `
			UPDATE auth.staff_auth_accounts
			   SET authorization_revision = authorization_revision + 1,
			       updated_at = clock_timestamp()
			 WHERE staff_id = $1
			 RETURNING authorization_revision
		`, targetID).Scan(&resultingRevision); err != nil {
			return 0, mapDatabaseError("increment staff authorization revision", err)
		}

		var auditRequestID, auditCorrelationID any
		if requestID != "" {
			auditRequestID = requestID
		}
		if correlationID != "" {
			auditCorrelationID = correlationID
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO auth.security_events (
				actor_staff_id, action, entity_type, entity_id, details,
				request_id, correlation_id
			)
			VALUES (
				$1, 'staff.authorization.changed', 'staff_account', $2::bigint::text,
				jsonb_build_object(
					'operation', $3::text,
					'role_code', $4::text,
					'authorization_revision', $5::bigint,
					'command_id', $6::uuid
				),
				$7, $8
			)
		`, actorID, targetID, operation, roleCode, resultingRevision, commandID,
			auditRequestID, auditCorrelationID); err != nil {
			return 0, mapDatabaseError("record staff authorization change", err)
		}
	}

	if _, err := tx.Exec(ctx, `
		UPDATE auth.authorization_commands
		   SET resulting_revision = $2, completed_at = clock_timestamp()
		 WHERE command_id = $1::uuid
	`, commandID, resultingRevision); err != nil {
		return 0, mapDatabaseError("complete authorization command", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, mapDatabaseError("commit staff authorization mutation", err)
	}
	return resultingRevision, nil
}
