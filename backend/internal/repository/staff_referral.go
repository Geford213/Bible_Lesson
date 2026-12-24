package repository

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

const (
	staffReferralCodePrefix            = "c_"
	staffReferralCuratorOnlyCodePrefix = "k_"
)

const staffReferralLegacyCodeBytes = 43

func validLegacyStaffReferralCode(code string) bool {
	if len(code) != len(staffReferralCodePrefix)+staffReferralLegacyCodeBytes ||
		!strings.HasPrefix(code, staffReferralCodePrefix) {
		return false
	}
	for _, char := range code[len(staffReferralCodePrefix):] {
		if (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') ||
			(char >= '0' && char <= '9') || char == '_' || char == '-' {
			continue
		}
		return false
	}
	return true
}

func validStaffReferralCode(code string) bool {
	if validLegacyStaffReferralCode(code) {
		return true
	}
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

func staffReferralLegacyCodeHMAC(key []byte, code string) []byte {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(code))
	return mac.Sum(nil)
}

// BackfillLegacyReferralCodes replaces every stored legacy bearer token with
// an HMAC-SHA256 digest and clears the plaintext in one transaction. Re-running
// this method is safe and leaves already migrated rows untouched.
func (r *StaffManagementRepository) BackfillLegacyReferralCodes(ctx context.Context) error {
	if r == nil || r.pool == nil || len(r.referralHMACKey) != 32 {
		return ErrInvalidState
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return mapDatabaseError("начать перенос старых реферальных кодов в HMAC", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	type legacyReferral struct {
		staffID int64
		code    string
	}
	rows, err := tx.Query(ctx, `
		SELECT staff_id, legacy_code
		FROM staff_referral_codes
		WHERE legacy_code IS NOT NULL
		ORDER BY staff_id
		FOR UPDATE
	`)
	if err != nil {
		return mapDatabaseError("прочитать старые реферальные коды для HMAC", err)
	}
	legacyCodes := make([]legacyReferral, 0)
	for rows.Next() {
		var item legacyReferral
		if err := rows.Scan(&item.staffID, &item.code); err != nil {
			rows.Close()
			return mapDatabaseError("прочитать старый реферальный код", err)
		}
		legacyCodes = append(legacyCodes, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return mapDatabaseError("перечислить старые реферальные коды", err)
	}
	rows.Close()

	for _, item := range legacyCodes {
		if !validLegacyStaffReferralCode(item.code) {
			return fmt.Errorf("staff referral legacy code for staff_id %d has an invalid format", item.staffID)
		}
		digest := staffReferralLegacyCodeHMAC(r.referralHMACKey, item.code)
		tag, err := tx.Exec(ctx, `
			UPDATE staff_referral_codes
			SET legacy_code_hmac = $2, legacy_code = NULL
			WHERE staff_id = $1 AND legacy_code = $3 AND legacy_code_hmac IS NULL
		`, item.staffID, digest, item.code)
		if err != nil {
			return mapDatabaseError("сохранить HMAC старого реферального кода", err)
		}
		if tag.RowsAffected() != 1 {
			return fmt.Errorf("staff referral legacy code for staff_id %d changed during HMAC backfill", item.staffID)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return mapDatabaseError("зафиксировать перенос старых реферальных кодов в HMAC", err)
	}
	return nil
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


// setStudentCourseModePolicyTx writes the Referrals-owned source of truth and
// keeps the legacy students column in sync until legacy Learning is removed.
func setStudentCourseModePolicyTx(ctx context.Context, tx pgx.Tx, studentID int64, policy string) error {
	switch policy {
	case "choice":
		if _, err := tx.Exec(ctx, "DELETE FROM public.student_course_mode_policies WHERE student_id = $1", studentID); err != nil {
			return mapDatabaseError("сбросить реферальное ограничение режима курса", err)
		}
	case "curator_only":
		if _, err := tx.Exec(ctx, "INSERT INTO public.student_course_mode_policies (student_id, course_mode_policy) VALUES ($1, 'curator_only') ON CONFLICT (student_id) DO UPDATE SET course_mode_policy = EXCLUDED.course_mode_policy, updated_at = now()", studentID); err != nil {
			return mapDatabaseError("сохранить реферальное ограничение режима курса", err)
		}
	default:
		return ErrInvalidInput
	}
	if _, err := tx.Exec(ctx, "UPDATE public.students SET course_mode_policy = $2 WHERE id = $1", studentID, policy); err != nil {
		return mapDatabaseError("обновить legacy projection режима курса", err)
	}
	return nil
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

	var legacyCodeHMAC []byte
	if validLegacyStaffReferralCode(code) {
		if len(r.referralHMACKey) != 32 {
			return domain.ReferralAssignmentResult{}, ErrInvalidState
		}
		legacyCodeHMAC = staffReferralLegacyCodeHMAC(r.referralHMACKey, code)
	}

	var curatorStaffID int64
	var courseModePolicy string
	err = tx.QueryRow(ctx, `
		SELECT staff.id,
		       CASE WHEN referral.curator_only_code = $1 THEN 'curator_only' ELSE 'choice' END
		FROM staff_referral_codes referral
		JOIN staff_accounts staff ON staff.id = referral.staff_id
		WHERE (referral.code = $1 OR referral.curator_only_code = $1
		       OR referral.legacy_code_hmac = $2)
		  AND staff.account_status = 'active'
		  AND EXISTS (
		    SELECT 1
		    FROM staff_role_assignments assignment
		    JOIN staff_roles role ON role.id = assignment.role_id
		    WHERE assignment.staff_id = staff.id
		      AND assignment.revoked_at IS NULL
		      AND role.role_code IN ('curator', 'administrator')
		  )
		FOR UPDATE OF staff, referral
	`, code, legacyCodeHMAC).Scan(&curatorStaffID, &courseModePolicy)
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
			if err := setStudentCourseModePolicyTx(ctx, tx, studentID, courseModePolicy); err != nil {
				return domain.ReferralAssignmentResult{}, err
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
	if err := setStudentCourseModePolicyTx(ctx, tx, studentID, courseModePolicy); err != nil {
		return domain.ReferralAssignmentResult{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.ReferralAssignmentResult{}, mapDatabaseError("зафиксировать реферальное назначение куратора", err)
	}
	return domain.ReferralAssignmentResult{
		CuratorStaffID: curatorStaffID, Assigned: true, CourseModePolicy: courseModePolicy,
	}, nil
}

// CreateLessonReferralCode stores an HMAC digest for a staff-owned invitation to
// a specific published lesson. The bearer token itself is never persisted.
func (r *StaffManagementRepository) CreateLessonReferralCode(
	ctx context.Context,
	staffID, courseID, lessonID int64,
	code string,
) (domain.StaffLessonReferralLink, error) {
	if r == nil || r.pool == nil || staffID <= 0 || courseID <= 0 || lessonID <= 0 ||
		!validStaffLessonReferralCode(code) {
		return domain.StaffLessonReferralLink{}, ErrInvalidInput
	}
	if len(r.referralHMACKey) != 32 {
		return domain.StaffLessonReferralLink{}, ErrInvalidState
	}

	digest := staffReferralLegacyCodeHMAC(r.referralHMACKey, code)
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return domain.StaffLessonReferralLink{}, mapDatabaseError("начать создание приглашения на урок", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var staffAllowed bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM staff_accounts staff
			WHERE staff.id = $1
			  AND staff.account_status = 'active'
			  AND EXISTS (
				  SELECT 1
				  FROM staff_role_assignments assignment
				  JOIN staff_roles role ON role.id = assignment.role_id
				  WHERE assignment.staff_id = staff.id
					AND assignment.revoked_at IS NULL
					AND role.role_code IN ('curator', 'administrator')
			  )
		)
	`, staffID).Scan(&staffAllowed); err != nil {
		return domain.StaffLessonReferralLink{}, mapDatabaseError("проверить сотрудника для приглашения на урок", err)
	}
	if !staffAllowed {
		return domain.StaffLessonReferralLink{}, ErrInvalidState
	}

	link := domain.StaffLessonReferralLink{
		Code: code, CourseID: courseID, LessonID: lessonID,
	}
	err = tx.QueryRow(ctx, `
		SELECT course.title, published.title
		FROM courses course
		JOIN course_lessons curriculum
		  ON curriculum.course_id = course.id
		 AND curriculum.lesson_id = $2
		JOIN LATERAL (
			SELECT version.id, version.title
			FROM lesson_versions version
			WHERE version.lesson_id = curriculum.lesson_id
			  AND version.status = 'published'
			ORDER BY version.version_number DESC, version.id DESC
			LIMIT 1
		) published ON TRUE
		WHERE course.id = $1
		  AND course.status = 'published'
		  AND EXISTS (
			  SELECT 1 FROM lesson_questions question
			  WHERE question.lesson_version_id = published.id
		  )
	`, courseID, lessonID).Scan(&link.CourseTitle, &link.LessonTitle)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.StaffLessonReferralLink{}, ErrNotFound
	}
	if err != nil {
		return domain.StaffLessonReferralLink{}, mapDatabaseError("проверить опубликованный урок для приглашения", err)
	}

	err = tx.QueryRow(ctx, `
		INSERT INTO staff_lesson_referral_codes (staff_id, course_id, lesson_id, code_hmac)
		VALUES ($1, $2, $3, $4)
		RETURNING created_at
	`, staffID, courseID, lessonID, digest).Scan(&link.CreatedAt)
	if err != nil {
		return domain.StaffLessonReferralLink{}, mapDatabaseError("сохранить приглашение на урок", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.StaffLessonReferralLink{}, mapDatabaseError("зафиксировать приглашение на урок", err)
	}
	return link, nil
}

// AssignStudentByLessonReferral resolves a token only while its owner is active
// and the target lesson remains published in the selected course.
func (r *StaffManagementRepository) AssignStudentByLessonReferral(
	ctx context.Context,
	studentID int64,
	code string,
) (domain.LessonReferralAssignmentResult, error) {
	if r == nil || r.pool == nil || studentID <= 0 || !validStaffLessonReferralCode(code) {
		return domain.LessonReferralAssignmentResult{}, ErrInvalidInput
	}
	if len(r.referralHMACKey) != 32 {
		return domain.LessonReferralAssignmentResult{}, ErrInvalidState
	}
	digest := staffReferralLegacyCodeHMAC(r.referralHMACKey, code)

	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return domain.LessonReferralAssignmentResult{}, mapDatabaseError("начать назначение по приглашению на урок", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var studentStatus string
	err = tx.QueryRow(ctx, `
		SELECT account_status FROM students WHERE id = $1 FOR UPDATE
	`, studentID).Scan(&studentStatus)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.LessonReferralAssignmentResult{}, ErrNotFound
	}
	if err != nil {
		return domain.LessonReferralAssignmentResult{}, mapDatabaseError("заблокировать ученика для назначения по приглашению", err)
	}
	if studentStatus != "active" {
		return domain.LessonReferralAssignmentResult{}, ErrInvalidState
	}

	result := domain.LessonReferralAssignmentResult{}
	err = tx.QueryRow(ctx, `
		SELECT staff.id, course.id, curriculum.lesson_id, course.title, published.title
		FROM staff_lesson_referral_codes referral
		JOIN staff_accounts staff ON staff.id = referral.staff_id
		JOIN courses course ON course.id = referral.course_id AND course.status = 'published'
		JOIN course_lessons curriculum
		  ON curriculum.course_id = course.id
		 AND curriculum.lesson_id = referral.lesson_id
		JOIN LATERAL (
			SELECT version.id, version.title
			FROM lesson_versions version
			WHERE version.lesson_id = curriculum.lesson_id
			  AND version.status = 'published'
			ORDER BY version.version_number DESC, version.id DESC
			LIMIT 1
		) published ON TRUE
		WHERE referral.code_hmac = $1
		  AND staff.account_status = 'active'
		  AND EXISTS (
			  SELECT 1
			  FROM staff_role_assignments assignment
			  JOIN staff_roles role ON role.id = assignment.role_id
			  WHERE assignment.staff_id = staff.id
				AND assignment.revoked_at IS NULL
				AND role.role_code IN ('curator', 'administrator')
		  )
		  AND EXISTS (
			  SELECT 1 FROM lesson_questions question
			  WHERE question.lesson_version_id = published.id
		  )
		FOR UPDATE OF staff
	`, digest).Scan(
		&result.CuratorStaffID, &result.CourseID, &result.LessonID,
		&result.CourseTitle, &result.LessonTitle,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.LessonReferralAssignmentResult{}, ErrNotFound
	}
	if err != nil {
		return domain.LessonReferralAssignmentResult{}, mapDatabaseError("проверить приглашение и его владельца", err)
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
		if previousStatus != "active" || previousCuratorID != result.CuratorStaffID {
			return domain.LessonReferralAssignmentResult{}, ErrConflict
		}
		result.AlreadyAssigned = true
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return domain.LessonReferralAssignmentResult{}, mapDatabaseError("проверить историю назначений куратора", err)
	} else {
		if err := assignStudentCuratorTx(
			ctx, tx, studentID, result.CuratorStaffID, nil, pgtype.Int8{},
			"student.curator.lesson_referral_assign",
		); err != nil {
			return domain.LessonReferralAssignmentResult{}, err
		}
		result.Assigned = true
	}

	if err := tx.Commit(ctx); err != nil {
		return domain.LessonReferralAssignmentResult{}, mapDatabaseError("зафиксировать назначение по приглашению на урок", err)
	}
	return result, nil
}

func validStaffLessonReferralCode(code string) bool {
	if len(code) != 64 || !strings.HasPrefix(code, "l_") {
		return false
	}
	raw, err := hex.DecodeString(code[2:])
	return err == nil && len(raw) == 31 && hex.EncodeToString(raw) == code[2:]
}
