package postgres

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/ports"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// StudentIdentityRepository owns the identity/profile projection directly.
// Every operation sets transaction-local RLS identity before touching students.
type StudentIdentityRepository struct {
	runtimePool *pgxpool.Pool
}

func NewStudentIdentityRepository(runtimePool, _ *pgxpool.Pool) *StudentIdentityRepository {
	return &StudentIdentityRepository{runtimePool: runtimePool}
}

var _ ports.StudentIdentityRepository = (*StudentIdentityRepository)(nil)

func (r *StudentIdentityRepository) beginScoped(ctx context.Context, studentID domain.StudentID, telegramID domain.TelegramUserID) (pgx.Tx, error) {
	if r == nil || r.runtimePool == nil {
		return nil, domain.ErrInvalidState
	}
	tx, err := r.runtimePool.Begin(ctx)
	if err != nil {
		return nil, mapIdentityDBError(err)
	}
	if _, err := tx.Exec(ctx, `
		SELECT set_config('app.rls_student_id', $1, true),
		       set_config('app.rls_telegram_id', $2, true)
	`, scopeIdentityID(int64(studentID)), scopeIdentityID(int64(telegramID))); err != nil {
		_ = tx.Rollback(ctx)
		return nil, mapIdentityDBError(err)
	}
	return tx, nil
}

func scopeIdentityID(id int64) string {
	if id <= 0 {
		return ""
	}
	return strconv.FormatInt(id, 10)
}

func scanIdentityStudent(row pgx.Row) (domain.Student, error) {
	var student domain.Student
	var username, preferredName pgtype.Text
	var lastActiveAt pgtype.Timestamptz
	err := row.Scan(
		&student.ID, &student.TelegramID, &student.DisplayName,
		&username, &preferredName, &student.Status,
		&student.RegisteredAt, &lastActiveAt, &student.UpdatedAt,
	)
	if err != nil {
		return domain.Student{}, err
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
	return student, nil
}

func identityOptional(value *string) any {
	if value == nil {
		return nil
	}
	normalized := strings.TrimSpace(*value)
	if normalized == "" {
		return nil
	}
	return normalized
}

func sameIdentityOptional(left, right *string) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return *left == *right
}

func (r *StudentIdentityRepository) EnsureByTelegramID(
	ctx context.Context,
	params domain.EnsureStudent,
) (domain.Student, error) {
	displayName := strings.TrimSpace(params.DisplayName)
	if r == nil || r.runtimePool == nil || params.TelegramID <= 0 || displayName == "" {
		return domain.Student{}, domain.ErrInvalidInput
	}
	tx, err := r.beginScoped(ctx, 0, params.TelegramID)
	if err != nil {
		return domain.Student{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	username := identityOptional(params.TelegramUsername)
	preferredName := identityOptional(params.PreferredName)

	student, activityDue, err := scanIdentityStudentWithActivityDue(tx.QueryRow(ctx, `
		SELECT id, telegram_id, display_name, telegram_username, preferred_name,
		       account_status, registered_at, last_active_at, updated_at,
		       last_active_at IS NULL OR last_active_at <= now() - interval '1 minute'
		FROM students
		WHERE telegram_id = $1 FOR UPDATE
	`, int64(params.TelegramID)))
	if errors.Is(err, pgx.ErrNoRows) {
		student, err = scanIdentityStudent(tx.QueryRow(ctx, `
			INSERT INTO students (telegram_id, display_name, telegram_username, preferred_name, last_active_at)
			VALUES ($1, $2, $3, $4, now())
			ON CONFLICT (telegram_id) DO NOTHING
			RETURNING id, telegram_id, display_name, telegram_username, preferred_name,
			          account_status, registered_at, last_active_at, updated_at
		`, int64(params.TelegramID), displayName, username, preferredName))
		if err == nil {
			if err := tx.Commit(ctx); err != nil {
				return domain.Student{}, mapIdentityDBError(err)
			}
			return student, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return domain.Student{}, mapIdentityDBError(err)
		}
		student, activityDue, err = scanIdentityStudentWithActivityDue(tx.QueryRow(ctx, `
			SELECT id, telegram_id, display_name, telegram_username, preferred_name,
			       account_status, registered_at, last_active_at, updated_at,
			       last_active_at IS NULL OR last_active_at <= now() - interval '1 minute'
			FROM students WHERE telegram_id = $1 FOR UPDATE
		`, int64(params.TelegramID)))
	}
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Student{}, domain.ErrNotFound
		}
		return domain.Student{}, mapIdentityDBError(err)
	}
	if student.Status == domain.AccountStatusBlocked {
		return domain.Student{}, domain.ErrInvalidState
	}
	profileChanged := student.DisplayName != displayName ||
		!sameIdentityOptional(student.TelegramUsername, params.TelegramUsername) ||
		(student.PreferredName == nil && preferredName != nil)
	needsUpdate := profileChanged || student.Status == domain.AccountStatusInactive || activityDue
	if !needsUpdate {
		if err := tx.Commit(ctx); err != nil {
			return domain.Student{}, mapIdentityDBError(err)
		}
		return student, nil
	}
	student, err = scanIdentityStudent(tx.QueryRow(ctx, `
		UPDATE students
		SET display_name = $2,
		    telegram_username = $3,
		    preferred_name = COALESCE(preferred_name, $4),
		    account_status = CASE WHEN account_status = 'inactive' THEN 'active' ELSE account_status END,
		    last_active_at = CASE WHEN $5 THEN now() ELSE last_active_at END,
		    updated_at = now()
		WHERE id = $1 AND account_status <> 'blocked'
		RETURNING id, telegram_id, display_name, telegram_username, preferred_name,
		          account_status, registered_at, last_active_at, updated_at
	`, int64(student.ID), displayName, username, preferredName, activityDue))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Student{}, domain.ErrInvalidState
		}
		return domain.Student{}, mapIdentityDBError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Student{}, mapIdentityDBError(err)
	}
	return student, nil
}

func scanIdentityStudentWithActivityDue(row pgx.Row) (domain.Student, bool, error) {
	var student domain.Student
	var username, preferredName pgtype.Text
	var lastActiveAt pgtype.Timestamptz
	var activityDue bool
	err := row.Scan(
		&student.ID, &student.TelegramID, &student.DisplayName, &username, &preferredName,
		&student.Status, &student.RegisteredAt, &lastActiveAt, &student.UpdatedAt, &activityDue,
	)
	if err != nil {
		return domain.Student{}, false, err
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

func (r *StudentIdentityRepository) GetByID(ctx context.Context, studentID domain.StudentID) (domain.Student, error) {
	if r == nil || r.runtimePool == nil || !studentID.Valid() {
		return domain.Student{}, domain.ErrInvalidInput
	}
	tx, err := r.beginScoped(ctx, studentID, 0)
	if err != nil {
		return domain.Student{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	student, err := scanIdentityStudent(tx.QueryRow(ctx, `
		SELECT id, telegram_id, display_name, telegram_username, preferred_name,
		       account_status, registered_at, last_active_at, updated_at
		FROM students WHERE id = $1
	`, int64(studentID)))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Student{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.Student{}, mapIdentityDBError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Student{}, mapIdentityDBError(err)
	}
	return student, nil
}

func (r *StudentIdentityRepository) GetByTelegramID(ctx context.Context, telegramID domain.TelegramUserID) (domain.Student, error) {
	if r == nil || r.runtimePool == nil || telegramID <= 0 {
		return domain.Student{}, domain.ErrInvalidInput
	}
	tx, err := r.beginScoped(ctx, 0, telegramID)
	if err != nil {
		return domain.Student{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	student, err := scanIdentityStudent(tx.QueryRow(ctx, `
		SELECT id, telegram_id, display_name, telegram_username, preferred_name,
		       account_status, registered_at, last_active_at, updated_at
		FROM students WHERE telegram_id = $1
	`, int64(telegramID)))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Student{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.Student{}, mapIdentityDBError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Student{}, mapIdentityDBError(err)
	}
	return student, nil
}

func (r *StudentIdentityRepository) UpdateProfile(ctx context.Context, params domain.UpdateStudentProfile) (domain.Student, error) {
	displayName := strings.TrimSpace(params.DisplayName)
	if r == nil || r.runtimePool == nil || !params.StudentID.Valid() || displayName == "" {
		return domain.Student{}, domain.ErrInvalidInput
	}
	tx, err := r.beginScoped(ctx, params.StudentID, 0)
	if err != nil {
		return domain.Student{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	student, err := scanIdentityStudent(tx.QueryRow(ctx, `
		UPDATE students
		SET display_name = $2, telegram_username = $3, preferred_name = $4, updated_at = now()
		WHERE id = $1 AND account_status <> 'blocked'
		RETURNING id, telegram_id, display_name, telegram_username, preferred_name,
		          account_status, registered_at, last_active_at, updated_at
	`, int64(params.StudentID), displayName, identityOptional(params.TelegramUsername), identityOptional(params.PreferredName)))
	if errors.Is(err, pgx.ErrNoRows) {
		var status string
		checkErr := tx.QueryRow(ctx, "SELECT account_status FROM students WHERE id = $1", int64(params.StudentID)).Scan(&status)
		if errors.Is(checkErr, pgx.ErrNoRows) {
			return domain.Student{}, domain.ErrNotFound
		}
		if checkErr != nil {
			return domain.Student{}, mapIdentityDBError(checkErr)
		}
		if status == string(domain.AccountStatusBlocked) {
			return domain.Student{}, domain.ErrInvalidState
		}
		return domain.Student{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.Student{}, mapIdentityDBError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Student{}, mapIdentityDBError(err)
	}
	return student, nil
}
