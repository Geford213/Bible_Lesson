package repository

import (
	"context"
	"encoding/hex"
	"errors"
	"strings"

	models "github.com/Quantum103/Tele_arch/user-service/internal/models"
	"github.com/jackc/pgx/v5"
)

// CreateStaffBusinessProfile persists only User-owned business data. The Auth
// account is still inactive and remains owned by Auth while the provisioning
// saga assigns its first role through the Auth internal API.
func (r *StaffManagementRepository) CreateStaffBusinessProfile(
	ctx context.Context, actorID, targetID int64, displayName, idempotencyKey string,
) (models.StaffAccountSummary, error) {
	displayName = strings.TrimSpace(displayName)
	idempotencyKey = strings.ToLower(strings.TrimSpace(idempotencyKey))
	if r == nil || r.pool == nil || actorID <= 0 || targetID <= 0 || actorID == targetID || displayName == "" || len(displayName) > 200 || len(idempotencyKey) != 64 {
		return models.StaffAccountSummary{}, ErrInvalidInput
	}
	if _, err := hex.DecodeString(idempotencyKey); err != nil { return models.StaffAccountSummary{}, ErrInvalidInput }
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil { return models.StaffAccountSummary{}, mapDatabaseError("begin staff business profile provisioning", err) }
	defer func() { _ = tx.Rollback(ctx) }()
	if err := requireActiveRoleTx(ctx, tx, actorID, "administrator"); err != nil { return models.StaffAccountSummary{}, err }

	inserted := false
	err = tx.QueryRow(ctx, `
		INSERT INTO "user".staff_profiles (
			staff_id, display_name, business_status, provisioning_state, provisioning_idempotency_key
		) VALUES ($1, $2, 'pending', 'pending', $3)
		ON CONFLICT (staff_id) DO NOTHING
		RETURNING staff_id
	`, targetID, displayName, idempotencyKey).Scan(new(int64))
	if err == nil { inserted = true } else if !errors.Is(err, pgx.ErrNoRows) {
		return models.StaffAccountSummary{}, mapDatabaseError("create User staff business profile", err)
	}

	var account models.StaffAccountSummary
	var storedName, storedKey string
	err = tx.QueryRow(ctx, `
		SELECT staff_id, display_name, created_at, COALESCE(provisioning_idempotency_key, '')
		FROM "user".staff_profiles WHERE staff_id = $1 FOR UPDATE
	`, targetID).Scan(&account.ID, &storedName, &account.CreatedAt, &storedKey)
	if errors.Is(err, pgx.ErrNoRows) { return models.StaffAccountSummary{}, ErrNotFound }
	if err != nil { return models.StaffAccountSummary{}, mapDatabaseError("read provisioned User staff profile", err) }
	if storedName != displayName || storedKey != idempotencyKey { return models.StaffAccountSummary{}, ErrConflict }
	account.DisplayName, account.AccountStatus = storedName, "pending"

	// Audit the creation once. Replaying this command must not append a second event.
	if inserted {
		if _, err := tx.Exec(ctx, `
			INSERT INTO "user".audit_outbox (actor_type, actor_id, action, entity_type, entity_id, details)
			VALUES ('staff', $1::text, 'staff.business_profile.provisioned', 'staff_profile', $2::text,
			        jsonb_build_object('business_status', 'pending'))
		`, actorID, targetID); err != nil {
			return models.StaffAccountSummary{}, mapDatabaseError("append staff profile provisioning audit event", err)
		}
	}
	if err := tx.Commit(ctx); err != nil { return models.StaffAccountSummary{}, mapDatabaseError("commit User staff business profile", err) }
	return account, nil
}

// GetStaffBusinessProvisioningState reads the saga state only for the exact command that created the profile.
func (r *StaffManagementRepository) GetStaffBusinessProvisioningState(ctx context.Context, staffID int64, idempotencyKey string) (string, error) {
	idempotencyKey = strings.ToLower(strings.TrimSpace(idempotencyKey))
	if r == nil || r.pool == nil || staffID <= 0 || len(idempotencyKey) != 64 { return "", ErrInvalidInput }
	if _, err := hex.DecodeString(idempotencyKey); err != nil { return "", ErrInvalidInput }
	ctx = withUserServiceRLSContext(ctx)
	var state string
	err := r.pool.QueryRow(ctx, `
		SELECT provisioning_state FROM "user".staff_profiles
		WHERE staff_id = $1 AND provisioning_idempotency_key = $2
	`, staffID, idempotencyKey).Scan(&state)
	if errors.Is(err, pgx.ErrNoRows) { return "", ErrConflict }
	if err != nil { return "", mapDatabaseError("read User staff provisioning state", err) }
	return state, nil
}

// SyncStaffAuthorizationProjection is retained for compatibility with callers
// that only have role data. New Auth integrations must use the permissions-aware
// method so the local projection reflects the complete versioned Auth snapshot.
func (r *StaffManagementRepository) SyncStaffAuthorizationProjection(
	ctx context.Context,
	staffID int64,
	authStatus string,
	roleCodes []string,
	revision int64,
	loginEmail string,
) error {
	return r.SyncStaffAuthorizationProjectionWithPermissions(
		ctx, staffID, authStatus, roleCodes, []string{}, revision, loginEmail,
	)
}

// SyncStaffAuthorizationProjectionWithPermissions stores the complete
// Auth-issued, versioned read projection. It is never an authority for grants.
func (r *StaffManagementRepository) SyncStaffAuthorizationProjectionWithPermissions(
	ctx context.Context,
	staffID int64,
	authStatus string,
	roleCodes, permissionCodes []string,
	revision int64,
	loginEmail string,
) error {
	if r == nil || r.pool == nil || staffID <= 0 || revision <= 0 ||
		(authStatus != "inactive" && authStatus != "active" && authStatus != "disabled") ||
		len(roleCodes) > 16 || len(permissionCodes) > 256 {
		return ErrInvalidInput
	}
	// This is an explicit trusted service write after the service accepted an
	// Auth-issued snapshot. Actor-scoped projection writes are denied by RLS.
	ctx = withUserServiceRLSContext(ctx)
	if roleCodes == nil {
		roleCodes = []string{}
	}
	if permissionCodes == nil {
		permissionCodes = []string{}
	}
	for _, role := range roleCodes {
		if role != "administrator" && role != "curator" {
			return ErrInvalidInput
		}
	}
	for _, permission := range permissionCodes {
		if !validStaffPermissionCode(permission) {
			return ErrInvalidInput
		}
	}
	_, err := r.pool.Exec(ctx, `
		INSERT INTO "user".staff_authorization_projection (
			staff_id, auth_status, role_codes, permission_codes,
			authorization_revision, login_email, observed_at, updated_at
		) VALUES ($1, $2, $3::text[], $4::text[], $5, NULLIF(lower($6), ''),
		          clock_timestamp(), clock_timestamp())
		ON CONFLICT (staff_id) DO UPDATE
		SET auth_status = EXCLUDED.auth_status,
		    role_codes = EXCLUDED.role_codes,
		    permission_codes = EXCLUDED.permission_codes,
		    authorization_revision = EXCLUDED.authorization_revision,
		    login_email = EXCLUDED.login_email,
		    observed_at = EXCLUDED.observed_at,
		    updated_at = EXCLUDED.updated_at
		WHERE "user".staff_authorization_projection.authorization_revision < EXCLUDED.authorization_revision
	`, staffID, authStatus, roleCodes, permissionCodes, revision, strings.TrimSpace(loginEmail))
	if err != nil {
		return mapDatabaseError("sync Auth authorization projection", err)
	}
	return nil
}

func validStaffPermissionCode(code string) bool {
	if len(code) == 0 || len(code) > 128 || code[0] < 'a' || code[0] > 'z' {
		return false
	}
	for i := 1; i < len(code); i++ {
		ch := code[i]
		if !((ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '_' || ch == '.') {
			return false
		}
	}
	return true
}

// SetStaffBusinessProvisioningState updates only the User-owned profile state.
func (r *StaffManagementRepository) SetStaffBusinessProvisioningState(
	ctx context.Context,
	staffID int64,
	businessStatus, provisioningState string,
) error {
	if r == nil || r.pool == nil || staffID <= 0 ||
		(businessStatus != "pending" && businessStatus != "active" && businessStatus != "suspended" && businessStatus != "terminated") ||
		(provisioningState != "pending" && provisioningState != "role_assigned" && provisioningState != "active" && provisioningState != "failed") {
		return ErrInvalidInput
	}
	tag, err := r.pool.Exec(ctx, `
		UPDATE "user".staff_profiles
		SET business_status = CASE WHEN business_status = 'pending' THEN $2 ELSE business_status END,
		    provisioning_state = $3,
		    provisioned_at = CASE WHEN $3 = 'active' THEN COALESCE(provisioned_at, clock_timestamp()) ELSE provisioned_at END,
		    updated_at = clock_timestamp()
		WHERE staff_id = $1
		  AND (provisioning_state <> 'active' OR $3 = 'active')
	`, staffID, businessStatus, provisioningState)
	if err != nil {
		return mapDatabaseError("update User staff business provisioning state", err)
	}
	if tag.RowsAffected() != 1 {
		var exists bool
		if err := r.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM "user".staff_profiles WHERE staff_id = $1)`, staffID).Scan(&exists); err != nil {
			return mapDatabaseError("verify User staff business profile after provisioning state update", err)
		}
		if exists {
			return ErrConflict
		}
		return ErrNotFound
	}
	return nil
}


// EnsureStaffBusinessProfileProjection bootstraps the User-owned profile for an
// Auth-verified legacy staff identity. It never writes Auth-owned credentials,
// status, MFA or role assignments. An existing User profile is preserved;
// only a placeholder "Staff <id>" display name may be enriched from Auth.
func (r *StaffManagementRepository) EnsureStaffBusinessProfileProjection(
	ctx context.Context,
	staffID int64,
	displayName string,
) error {
	displayName = strings.TrimSpace(displayName)
	if r == nil || r.pool == nil || staffID <= 0 || displayName == "" || len(displayName) > 200 {
		return ErrInvalidInput
	}
	ctx = withUserServiceRLSContext(ctx)

	_, err := r.pool.Exec(ctx, `
		INSERT INTO "user".staff_profiles (
			staff_id, display_name, business_status, provisioning_state, provisioned_at
		)
		VALUES ($1, $2, 'active', 'active', clock_timestamp())
		ON CONFLICT (staff_id) DO NOTHING
	`, staffID, displayName)
	if err != nil {
		return mapDatabaseError("bootstrap User staff business profile projection", err)
	}

	_, err = r.pool.Exec(ctx, `
		UPDATE "user".staff_profiles
		SET display_name = $2,
		    updated_at = clock_timestamp()
		WHERE staff_id = $1
		  AND display_name = 'Staff ' || $1::text
		  AND display_name <> $2
	`, staffID, displayName)
	if err != nil {
		return mapDatabaseError("enrich User staff business profile projection", err)
	}
	return nil
}
