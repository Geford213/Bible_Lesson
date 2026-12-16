package repository

import (
	"context"
	"encoding/hex"
	"errors"
	"strings"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

const (
	staffReferralCodePrefix            = "c_"
	staffReferralCuratorOnlyCodePrefix = "k_"
)

func validStaffReferralCode(code string) bool {
	if len(code) != 64 ||
		(!strings.HasPrefix(code, staffReferralCodePrefix) &&
			!strings.HasPrefix(code, staffReferralCuratorOnlyCodePrefix)) {
		return false
	}
	encoded := code[2:]
	if len(encoded) != 62 {
		return false
	}
	raw, err := hex.DecodeString(encoded)
	return err == nil && len(raw) == 31 && hex.EncodeToString(raw) == encoded
}

// GetReferralCode reads an existing curator token without generating one.
// Missing tokens remain missing until the explicit create operation is requested.
func (r *StaffManagementRepository) GetReferralCode(
	ctx context.Context,
	staffID int64,
) (domain.StaffReferralCode, error) {
	if staffID <= 0 {
		return domain.StaffReferralCode{}, ErrInvalidInput
	}

	var allowed bool
	if err := r.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM staff_accounts staff
			JOIN staff_role_assignments assignment
			  ON assignment.staff_id = staff.id AND assignment.revoked_at IS NULL
			JOIN staff_roles role ON role.id = assignment.role_id
			WHERE staff.id = $1
			  AND staff.account_status = 'active'
			  AND role.role_code IN ('curator', 'administrator')
		)
	`, staffID).Scan(&allowed); err != nil {
		return domain.StaffReferralCode{}, mapDatabaseError("проверить доступ к реферальному коду", err)
	}
	if !allowed {
		return domain.StaffReferralCode{}, ErrInvalidState
	}

	var referral domain.StaffReferralCode
	err := r.pool.QueryRow(ctx, `
		SELECT staff_id, code, curator_only_code, created_at
		FROM staff_referral_codes
		WHERE staff_id = $1
	`, staffID).Scan(&referral.StaffID, &referral.Code, &referral.CuratorOnlyCode, &referral.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.StaffReferralCode{}, ErrNotFound
	}
	if err != nil {
		return domain.StaffReferralCode{}, mapDatabaseError("прочитать реферальный код", err)
	}
	return referral, nil
}

func (r *StaffManagementRepository) GetOrCreateReferralCode(
	ctx context.Context,
	staffID int64,
	candidateCode, candidateCuratorOnlyCode string,
) (domain.StaffReferralCode, error) {
	if staffID <= 0 || !validStaffReferralCode(candidateCode) ||
		!validStaffReferralCode(candidateCuratorOnlyCode) ||
		!strings.HasPrefix(candidateCode, staffReferralCodePrefix) ||
		!strings.HasPrefix(candidateCuratorOnlyCode, staffReferralCuratorOnlyCodePrefix) {
		return domain.StaffReferralCode{}, ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return domain.StaffReferralCode{}, mapDatabaseError("начать получение реферального кода", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var accountStatus string
	var hasCuratorRole bool
	err = tx.QueryRow(ctx, `
		SELECT staff.account_status,
		       EXISTS (
		         SELECT 1
		         FROM staff_role_assignments assignment
		         JOIN staff_roles role ON role.id = assignment.role_id
		         WHERE assignment.staff_id = staff.id
		           AND assignment.revoked_at IS NULL
		           AND role.role_code IN ('curator', 'administrator')
		       )
		FROM staff_accounts staff
		WHERE staff.id = $1
		FOR UPDATE OF staff
	`, staffID).Scan(&accountStatus, &hasCuratorRole)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.StaffReferralCode{}, ErrNotFound
	}
	if err != nil {
		return domain.StaffReferralCode{}, mapDatabaseError("проверить сотрудника для реферального кода", err)
	}
	if accountStatus != "active" || !hasCuratorRole {
		return domain.StaffReferralCode{}, ErrInvalidState
	}

	var referral domain.StaffReferralCode
	err = tx.QueryRow(ctx, `
		SELECT staff_id, code, curator_only_code, created_at
		FROM staff_referral_codes
		WHERE staff_id = $1
	`, staffID).Scan(&referral.StaffID, &referral.Code, &referral.CuratorOnlyCode, &referral.CreatedAt)
	if err == nil {
		if err := tx.Commit(ctx); err != nil {
			return domain.StaffReferralCode{}, mapDatabaseError("зафиксировать получение реферального кода", err)
		}
		return referral, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return domain.StaffReferralCode{}, mapDatabaseError("получить существующий реферальный код", err)
	}

	err = tx.QueryRow(ctx, `
		INSERT INTO staff_referral_codes (staff_id, code, curator_only_code)
		VALUES ($1, $2, $3)
		RETURNING staff_id, code, curator_only_code, created_at
	`, staffID, candidateCode, candidateCuratorOnlyCode).Scan(&referral.StaffID, &referral.Code, &referral.CuratorOnlyCode, &referral.CreatedAt)
	if err != nil {
		return domain.StaffReferralCode{}, mapDatabaseError("сохранить реферальный код", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.StaffReferralCode{}, mapDatabaseError("зафиксировать реферальный код", err)
	}
	return referral, nil
}

func (r *StaffManagementRepository) AssignStudentByReferral(
	ctx context.Context,
	studentID int64,
	code string,
) (domain.ReferralAssignmentResult, error) {
	if studentID <= 0 || !validStaffReferralCode(code) {
		return domain.ReferralAssignmentResult{}, ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return domain.ReferralAssignmentResult{}, mapDatabaseError("начать реферальное назначение", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var studentStatus string
	err = tx.QueryRow(ctx, `
		SELECT account_status FROM students WHERE id = $1 FOR UPDATE
	`, studentID).Scan(&studentStatus)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ReferralAssignmentResult{}, ErrNotFound
	}
	if err != nil {
		return domain.ReferralAssignmentResult{}, mapDatabaseError("заблокировать ученика для реферального назначения", err)
	}
	if studentStatus != "active" {
		return domain.ReferralAssignmentResult{}, ErrInvalidState
	}

	var curatorStaffID int64
	var courseModePolicy string
	err = tx.QueryRow(ctx, `
		SELECT staff.id,
		       CASE WHEN referral.curator_only_code = $1 THEN 'curator_only' ELSE 'choice' END
		FROM staff_referral_codes referral
		JOIN staff_accounts staff ON staff.id = referral.staff_id
		WHERE (referral.code = $1 OR referral.curator_only_code = $1)
		  AND staff.account_status = 'active'
		  AND EXISTS (
		    SELECT 1
		    FROM staff_role_assignments assignment
		    JOIN staff_roles role ON role.id = assignment.role_id
		    WHERE assignment.staff_id = staff.id
		      AND assignment.revoked_at IS NULL
		      AND role.role_code IN ('curator', 'administrator')
		  )
		FOR UPDATE OF staff
	`, code).Scan(&curatorStaffID, &courseModePolicy)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ReferralAssignmentResult{}, ErrNotFound
	}
	if err != nil {
		return domain.ReferralAssignmentResult{}, mapDatabaseError("проверить реферальный код и куратора", err)
	}

	var previousCuratorID int64
	var previousStatus string
	err = tx.QueryRow(ctx, `
		SELECT curator_staff_id, status
		FROM student_curator_assignments
		WHERE student_id = $1
		ORDER BY assigned_at DESC, id DESC
		LIMIT 1
		FOR UPDATE
	`, studentID).Scan(&previousCuratorID, &previousStatus)
	if err == nil {
		if previousStatus == "active" && previousCuratorID == curatorStaffID {
			if _, err := tx.Exec(ctx, "UPDATE students SET course_mode_policy = $2 WHERE id = $1", studentID, courseModePolicy); err != nil {
				return domain.ReferralAssignmentResult{}, mapDatabaseError("сохранить режим новых курсов по повторной ссылке", err)
			}
			if err := tx.Commit(ctx); err != nil {
				return domain.ReferralAssignmentResult{}, mapDatabaseError("зафиксировать повторную проверку реферального назначения", err)
			}
			return domain.ReferralAssignmentResult{
				CuratorStaffID: curatorStaffID, AlreadyAssigned: true, CourseModePolicy: courseModePolicy,
			}, nil
		}
		return domain.ReferralAssignmentResult{}, ErrConflict
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return domain.ReferralAssignmentResult{}, mapDatabaseError("проверить историю назначений куратора", err)
	}

	if err := assignStudentCuratorTx(ctx, tx, studentID, curatorStaffID, nil, pgtype.Int8{}, "student.curator.referral_assign"); err != nil {
		return domain.ReferralAssignmentResult{}, err
	}
	if _, err := tx.Exec(ctx, "UPDATE students SET course_mode_policy = $2 WHERE id = $1", studentID, courseModePolicy); err != nil {
		return domain.ReferralAssignmentResult{}, mapDatabaseError("сохранить режим новых курсов по реферальной ссылке", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.ReferralAssignmentResult{}, mapDatabaseError("зафиксировать реферальное назначение куратора", err)
	}
	return domain.ReferralAssignmentResult{
		CuratorStaffID: curatorStaffID, Assigned: true, CourseModePolicy: courseModePolicy,
	}, nil
}
