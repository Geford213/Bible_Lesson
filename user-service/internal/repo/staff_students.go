package repository

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	models "github.com/Quantum103/Tele_arch/user-service/internal/models"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

func (r *StaffManagementRepository) ListStudentsForStaff(ctx context.Context, actorID int64) ([]models.AdminStudent, error) {
	if r == nil || r.pool == nil || actorID <= 0 {
		return nil, ErrInvalidInput
	}
	if err := requireActiveRole(ctx, r.pool, actorID, "administrator", "curator"); err != nil {
		return nil, err
	}

	actorRevision := ActorAuthorizationRevision(ctx, actorID)
	var revision any
	if actorRevision > 0 {
		revision = actorRevision
	}
	var admin, curator bool
	if err := r.pool.QueryRow(ctx, `
		SELECT
			COALESCE(
				profile.business_status = 'active'
				AND authorization.auth_status = 'active'
				AND authorization.role_codes @> ARRAY['administrator']::text[]
				AND ($2::bigint IS NULL OR authorization.authorization_revision = $2),
				false
			),
			COALESCE(
				profile.business_status = 'active'
				AND authorization.auth_status = 'active'
				AND authorization.role_codes @> ARRAY['curator']::text[]
				AND ($2::bigint IS NULL OR authorization.authorization_revision = $2),
				false
			)
		FROM "user".staff_profiles profile
		LEFT JOIN "user".staff_authorization_projection authorization
		  ON authorization.staff_id = profile.staff_id
		WHERE profile.staff_id = $1
	`, actorID, revision).Scan(&admin, &curator); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrUnauthorized
		}
		return nil, mapDatabaseError("check current Auth scope for student list", err)
	}
	if !admin && !curator {
		return nil, ErrUnauthorized
	}

	rows, err := r.pool.Query(ctx, `
		SELECT student.id, student.telegram_id, student.display_name,
		       student.telegram_username, student.preferred_name, student.staff_label,
		       student.account_status,
		       COALESCE(NULLIF(student.course_mode_policy, ''), 'choice'),
		       student.registered_at, student.last_active_at,
		       assignment.curator_staff_id, curator.display_name
		FROM "user".students student
		LEFT JOIN LATERAL (
			SELECT current_assignment.curator_staff_id, staff.display_name
			FROM "user".student_curator_assignments current_assignment
			JOIN "user".staff_profiles staff
			  ON staff.staff_id = current_assignment.curator_staff_id
			 AND staff.business_status = 'active'
			JOIN "user".staff_authorization_projection authorization
			  ON authorization.staff_id = staff.staff_id
			 AND authorization.auth_status = 'active'
			 AND authorization.role_codes @> ARRAY['curator']::text[]
			WHERE current_assignment.student_id = student.id
			  AND current_assignment.status = 'active'
			ORDER BY current_assignment.assigned_at DESC, current_assignment.id DESC
			LIMIT 1
		) assignment ON TRUE
		LEFT JOIN "user".staff_profiles curator
		  ON curator.staff_id = assignment.curator_staff_id
		WHERE $2 OR EXISTS (
			SELECT 1
			FROM "user".student_curator_assignments assigned
			WHERE assigned.student_id = student.id
			  AND assigned.curator_staff_id = $1
			  AND assigned.status = 'active'
		)
		ORDER BY COALESCE(student.last_active_at, student.registered_at) DESC, student.id DESC
	`, actorID, admin)
	if err != nil {
		return nil, mapDatabaseError("list students for staff", err)
	}
	defer rows.Close()

	result := make([]models.AdminStudent, 0)
	for rows.Next() {
		var student models.AdminStudent
		var username, preferred, label, curatorName pgtype.Text
		var lastActive pgtype.Timestamptz
		var curatorID pgtype.Int8
		if err := rows.Scan(
			&student.ID, &student.TelegramID, &student.DisplayName,
			&username, &preferred, &label, &student.AccountStatus,
			&student.CourseModePolicy, &student.RegisteredAt, &lastActive,
			&curatorID, &curatorName,
		); err != nil {
			return nil, mapDatabaseError("scan staff student list", err)
		}
		if username.Valid {
			value := username.String
			student.TelegramUsername = &value
		}
		if preferred.Valid {
			value := preferred.String
			student.PreferredName = &value
		}
		if label.Valid {
			value := label.String
			student.StaffLabel = &value
		}
		if lastActive.Valid {
			value := lastActive.Time
			student.LastActiveAt = &value
		}
		if curatorID.Valid {
			value := curatorID.Int64
			student.CuratorStaffID = &value
		}
		if curatorName.Valid {
			value := curatorName.String
			student.CuratorDisplayName = &value
		}
		result = append(result, student)
	}
	if err := rows.Err(); err != nil {
		return nil, mapDatabaseError("iterate staff student list", err)
	}
	return result, nil
}

func (r *StaffManagementRepository) SetStudentLabel(ctx context.Context, actorID, studentID int64, label string) error {
	label = strings.TrimSpace(label)
	if r == nil || r.pool == nil || actorID <= 0 || studentID <= 0 ||
		!utf8.ValidString(label) || utf8.RuneCountInString(label) > 120 ||
		strings.ContainsAny(label, "\r\n\t") {
		return ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return mapDatabaseError("begin student label update", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	actorIDFromContext, revision, hasActor := ActorRLSIdentity(ctx)
	var expectedRevision any
	if hasActor {
		if actorIDFromContext != actorID {
			return ErrUnauthorized
		}
		expectedRevision = revision
	}
	var allowed bool
	err = tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM "user".staff_profiles profile
			JOIN "user".staff_authorization_projection authorization
			  ON authorization.staff_id = profile.staff_id
			WHERE profile.staff_id = $1
			  AND profile.business_status = 'active'
			  AND authorization.auth_status = 'active'
			  AND (
				authorization.role_codes @> ARRAY['administrator']::text[]
				OR (
					authorization.role_codes @> ARRAY['curator']::text[]
					AND EXISTS (
						SELECT 1
						FROM "user".student_curator_assignments assignment
						WHERE assignment.student_id = $2
						  AND assignment.curator_staff_id = profile.staff_id
						  AND assignment.status = 'active'
					)
				)
			  )
			  AND ($3::bigint IS NULL OR authorization.authorization_revision = $3)
		)
	`, actorID, studentID, expectedRevision).Scan(&allowed)
	if err != nil {
		return mapDatabaseError("check permission to update student label", err)
	}
	if !allowed {
		return ErrNotFound
	}

	var status string
	if err := tx.QueryRow(ctx, `
		SELECT account_status
		FROM "user".students
		WHERE id = $1
		FOR UPDATE
	`, studentID).Scan(&status); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return mapDatabaseError("lock student for label update", err)
	}
	if status != "active" {
		return ErrInvalidState
	}

	if _, err := tx.Exec(ctx, `
		UPDATE "user".students
		SET staff_label = NULLIF($2, ''), updated_at = clock_timestamp()
		WHERE id = $1
	`, studentID, label); err != nil {
		return mapDatabaseError("update student label", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO "user".audit_outbox (
			actor_type, actor_id, action, entity_type, entity_id, details
		)
		VALUES (
			'staff', $1::text, 'student.staff_label.update', 'student', $2::text,
			jsonb_build_object('staff_label_set', $3::boolean)
		)
	`, actorID, studentID, label != ""); err != nil {
		return mapDatabaseError("audit student label update", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return mapDatabaseError("commit student label update", err)
	}
	return nil
}

// CanStaffAccessStudent validates current Auth authorization projection and
// the User-owned assignment relationship. Lessons verifies its own enrollment
// and attempt identifiers after this User identity decision.
func (r *StaffManagementRepository) CanStaffAccessStudent(ctx context.Context, staffID, studentID int64) error {
	if r == nil || r.pool == nil || staffID <= 0 || studentID <= 0 {
		return ErrInvalidInput
	}
	if err := requireActiveRole(ctx, r.pool, staffID, "administrator", "curator"); err != nil {
		return err
	}

	actorID, revision, hasActor := ActorRLSIdentity(ctx)
	var expectedRevision any
	if hasActor {
		if actorID != staffID {
			return ErrUnauthorized
		}
		expectedRevision = revision
	}

	var studentExists, allowed bool
	if err := r.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM "user".students
			WHERE id = $1 AND account_status = 'active'
		)
	`, studentID).Scan(&studentExists); err != nil {
		return mapDatabaseError("check student for staff authorization", err)
	}
	if !studentExists {
		return ErrNotFound
	}

	err := r.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM "user".staff_profiles profile
			JOIN "user".staff_authorization_projection authorization
			  ON authorization.staff_id = profile.staff_id
			WHERE profile.staff_id = $1
			  AND profile.business_status = 'active'
			  AND authorization.auth_status = 'active'
			  AND (
				authorization.role_codes @> ARRAY['administrator']::text[]
				OR (
					authorization.role_codes @> ARRAY['curator']::text[]
					AND EXISTS (
						SELECT 1
						FROM "user".student_curator_assignments assignment
						WHERE assignment.student_id = $2
						  AND assignment.curator_staff_id = profile.staff_id
						  AND assignment.status = 'active'
					)
				)
			  )
			  AND ($3::bigint IS NULL OR authorization.authorization_revision = $3)
		)
	`, staffID, studentID, expectedRevision).Scan(&allowed)
	if err != nil {
		return mapDatabaseError("authorize staff access to student", err)
	}
	if !allowed {
		return ErrNotFound
	}
	return nil
}
