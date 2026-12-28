package repository

import (
	"context"
	"errors"
	"strings"

	"github.com/Quantum103/Tele_arch/user-service/internal/models"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

func (r *StudentRepository) EnsureByTelegramID(ctx context.Context, params EnsureStudentParams) (Student, error) {
	ctx = withTelegramRLS(ctx, params.TelegramID)
	displayName := strings.TrimSpace(params.DisplayName)
	if params.TelegramID <= 0 || displayName == "" {
		return Student{}, ErrInvalidInput
	}

	username := normalizeOptionalString(params.TelegramUsername)
	preferredName := normalizeOptionalString(params.PreferredName)

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return Student{}, mapDatabaseError("начать регистрацию ученика Telegram", err)
	}
	defer func() {
		_ = tx.Rollback(context.Background())
	}()

	student, activityDue, err := scanStudentWithActivityDue(tx.QueryRow(ctx, `
		SELECT id, telegram_id, display_name, telegram_username, preferred_name,
		       account_status, registered_at, last_active_at, updated_at,
		       last_active_at IS NULL OR last_active_at <= now() - interval '1 minute'
		FROM "user".students
		WHERE telegram_id = $1
		FOR UPDATE
	`, params.TelegramID))

	if errors.Is(err, pgx.ErrNoRows) {
		// DO NOTHING сохраняет атомарность регистрации при параллельных /start,
		// не создавая новую версию строки при конфликте.
		student, err = scanStudent(tx.QueryRow(ctx, `
			INSERT INTO "user".students (
				telegram_id, display_name, telegram_username, preferred_name, last_active_at
			)
			VALUES ($1, $2, $3, $4, now())
			ON CONFLICT (telegram_id) DO NOTHING
			RETURNING id, telegram_id, display_name, telegram_username, preferred_name,
			          account_status, registered_at, last_active_at, updated_at
		`, params.TelegramID, displayName, username, preferredName))
		if err == nil {
			if commitErr := tx.Commit(ctx); commitErr != nil {
				return Student{}, mapDatabaseError("завершить регистрацию ученика Telegram", commitErr)
			}
			return student, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return Student{}, mapDatabaseError("создать ученика Telegram", err)
		}

		// Другой запрос мог зарегистрировать тот же Telegram ID после первого
		// SELECT. Новый SQL-оператор в READ COMMITTED увидит уже зафиксированную строку.
		student, activityDue, err = scanStudentWithActivityDue(tx.QueryRow(ctx, `
			SELECT id, telegram_id, display_name, telegram_username, preferred_name,
			       account_status, registered_at, last_active_at, updated_at,
			       last_active_at IS NULL OR last_active_at <= now() - interval '1 minute'
			FROM "user".students
			WHERE telegram_id = $1
			FOR UPDATE
		`, params.TelegramID))
	}
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Student{}, ErrNotFound
		}
		return Student{}, mapDatabaseError("найти ученика Telegram", err)
	}

	// Блокировка проверяется на актуальной заблокированной строке под row lock.
	// Никакого локального кэша статуса аккаунта здесь нет.
	if student.AccountStatus == "blocked" {
		return Student{}, ErrInvalidState
	}

	profileChanged := student.DisplayName != displayName ||
		!sameOptionalString(student.TelegramUsername, username) ||
		(student.PreferredName == nil && preferredName != nil)
	needsUpdate := profileChanged || student.AccountStatus == "inactive" || activityDue
	if !needsUpdate {
		if commitErr := tx.Commit(ctx); commitErr != nil {
			return Student{}, mapDatabaseError("завершить проверку ученика Telegram", commitErr)
		}
		return student, nil
	}

	student, err = scanStudent(tx.QueryRow(ctx, `
		UPDATE "user".students
		SET display_name = $2,
		    telegram_username = $3,
		    preferred_name = COALESCE(preferred_name, $4),
		    account_status = CASE WHEN account_status = 'inactive' THEN 'active' ELSE account_status END,
		    last_active_at = CASE WHEN $5 THEN now() ELSE last_active_at END,
		    updated_at = now()
		WHERE id = $1 AND account_status <> 'blocked'
		RETURNING id, telegram_id, display_name, telegram_username, preferred_name,
		          account_status, registered_at, last_active_at, updated_at
	`, student.ID, displayName, username, preferredName, activityDue))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Student{}, ErrInvalidState
		}
		return Student{}, mapDatabaseError("обновить ученика Telegram", err)
	}

	if commitErr := tx.Commit(ctx); commitErr != nil {
		return Student{}, mapDatabaseError("завершить обновление ученика Telegram", commitErr)
	}
	return student, nil
}

func scanStudentWithActivityDue(row pgx.Row) (Student, bool, error) {
	var student Student
	var username, preferredName pgtype.Text
	var lastActiveAt pgtype.Timestamptz
	var activityDue bool

	err := row.Scan(
		&student.ID, &student.TelegramID, &student.DisplayName,
		&username, &preferredName, &student.AccountStatus,
		&student.RegisteredAt, &lastActiveAt, &student.UpdatedAt, &activityDue,
	)
	if err != nil {
		return Student{}, false, err
	}
	if username.Valid {
		value := username.String
		student.TelegramUsername = &value
	}
	if preferredName.Valid {
		value := preferredName.String
		student.PreferredName = &value
	}
	if lastActiveAt.Valid {
		value := lastActiveAt.Time
		student.LastActiveAt = &value
	}
	return student, activityDue, nil
}

func sameOptionalString(left, right *string) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return *left == *right
}

func (r *StudentRepository) GetByID(ctx context.Context, studentID int64) (Student, error) {
	ctx = withStudentRLS(ctx, studentID)
	if studentID <= 0 {
		return Student{}, ErrInvalidInput
	}
	student, err := scanStudent(r.pool.QueryRow(ctx, `
		SELECT id, telegram_id, display_name, telegram_username, preferred_name,
		       account_status, registered_at, last_active_at, updated_at
		FROM "user".students
		WHERE id = $1
	`, studentID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Student{}, ErrNotFound
		}
		return Student{}, mapDatabaseError("получить ученика по внутреннему ID", err)
	}
	return student, nil
}

func (r *StudentRepository) UpdateProfile(ctx context.Context, params UpdateStudentProfileParams) (Student, error) {
	ctx = withStudentRLS(ctx, params.StudentID)
	if params.StudentID <= 0 || strings.TrimSpace(params.DisplayName) == "" {
		return Student{}, ErrInvalidInput
	}
	student, err := scanStudent(r.pool.QueryRow(ctx, `
		UPDATE "user".students
		SET display_name = $2,
		    telegram_username = $3,
		    preferred_name = $4,
		    updated_at = now()
		WHERE id = $1 AND account_status <> 'blocked'
		RETURNING id, telegram_id, display_name, telegram_username, preferred_name,
		          account_status, registered_at, last_active_at, updated_at
	`, params.StudentID, strings.TrimSpace(params.DisplayName),
		normalizeOptional(params.TelegramUsername), normalizeOptional(params.PreferredName)))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			var exists bool
			if checkErr := r.pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM "user".students WHERE id = $1)", params.StudentID).Scan(&exists); checkErr != nil {
				return Student{}, mapDatabaseError("проверить ученика перед обновлением профиля", checkErr)
			}
			if !exists {
				return Student{}, ErrNotFound
			}
			return Student{}, ErrInvalidState
		}
		return Student{}, mapDatabaseError("обновить профиль ученика", err)
	}
	return student, nil
}

// EnsureCuratorAssigned assigns an unassigned active student to the least-loaded
// active curator, regardless of Telegram linkage.
func (r *StudentRepository) EnsureCuratorAssigned(ctx context.Context, studentID int64) error {
	ctx = withStudentRLS(ctx, studentID)
	if studentID <= 0 {
		return ErrInvalidInput
	}

	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return mapDatabaseError("начать автоматическое назначение куратора", err)
	}
	defer func() {
		_ = tx.Rollback(context.Background())
	}()

	if _, err := lockActiveStudent(ctx, tx, studentID); err != nil {
		return err
	}
	if err := ensureCoordinatorAssignedTx(ctx, tx, r.pool.systemPool, studentID, "student.curator.auto_assign"); err != nil {
		if errors.Is(err, errNoAvailableCoordinator) {
			return domain.ErrNoCurator
		}
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return mapDatabaseError("зафиксировать автоматическое назначение куратора", err)
	}
	return nil
}


// GetCourseModePolicy returns the referral policy owned by User Service.
func (r *StudentRepository) GetCourseModePolicy(ctx context.Context, studentID int64) (string, error) {
	ctx = withStudentRLS(ctx, studentID)
	if studentID <= 0 {
		return "", ErrInvalidInput
	}
	var policy string
	err := r.pool.QueryRow(ctx, `
		SELECT COALESCE(NULLIF(course_mode_policy, ''), 'choice')
		FROM "user".students
		WHERE id = $1
	`, studentID).Scan(&policy)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", mapDatabaseError("получить политику режима курса ученика", err)
	}
	return policy, nil
}

// HasActiveCurator reports whether the student currently has an eligible active assignment.
func (r *StudentRepository) HasActiveCurator(ctx context.Context, studentID int64) (bool, error) {
	ctx = withSystemAccess(ctx)
	if studentID <= 0 {
		return false, ErrInvalidInput
	}
	var hasCurator bool
	err := r.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM "user".student_curator_assignments assignment
			JOIN "user".staff_accounts staff ON staff.id = assignment.curator_staff_id
			WHERE assignment.student_id = $1
			  AND assignment.status = 'active'
			  AND staff.account_status = 'active'
			  AND EXISTS (
				  SELECT 1
				  FROM "user".staff_role_assignments role_assignment
				  JOIN "user".staff_roles role ON role.id = role_assignment.role_id
				  WHERE role_assignment.staff_id = staff.id
				    AND role_assignment.revoked_at IS NULL
				    AND role.role_code IN ('curator', 'administrator')
			  )
		)
		FROM "user".students
		WHERE id = $1
	`, studentID).Scan(&hasCurator)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrNotFound
	}
	if err != nil {
		return false, mapDatabaseError("проверить активное назначение куратора", err)
	}
	return hasCurator, nil
}


// GetActiveCuratorStaffID returns the current eligible assignment without exposing
// any Lessons-owned data. System scope is required because the operation joins staff roles.
func (r *StudentRepository) GetActiveCuratorStaffID(ctx context.Context, studentID int64) (*int64, error) {
	ctx = withSystemAccess(ctx)
	if studentID <= 0 {
		return nil, ErrInvalidInput
	}
	var curatorID pgtype.Int8
	err := r.pool.QueryRow(ctx, `
		SELECT (
			SELECT assignment.curator_staff_id
			FROM "user".student_curator_assignments assignment
			JOIN "user".staff_accounts staff ON staff.id = assignment.curator_staff_id
			  AND staff.account_status = 'active'
			WHERE assignment.student_id = student.id
			  AND assignment.status = 'active'
			  AND EXISTS (
				  SELECT 1
				  FROM "user".staff_role_assignments role_assignment
				  JOIN "user".staff_roles role ON role.id = role_assignment.role_id
				  WHERE role_assignment.staff_id = staff.id
				    AND role_assignment.revoked_at IS NULL
				    AND role.role_code IN ('curator', 'administrator')
			  )
			ORDER BY assignment.assigned_at DESC, assignment.id DESC
			LIMIT 1
		)
		FROM "user".students student
		WHERE student.id = $1
	`, studentID).Scan(&curatorID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, mapDatabaseError("get active curator for learning context", err)
	}
	if !curatorID.Valid {
		return nil, nil
	}
	value := curatorID.Int64
	return &value, nil
}
