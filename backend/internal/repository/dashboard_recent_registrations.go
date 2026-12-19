package repository

import (
	"context"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

const dashboardRecentRegistrationsQuery = `
WITH actor_scope AS (
    SELECT actor.id,
           BOOL_OR(role.role_code = 'administrator') AS is_admin,
           BOOL_OR(role.role_code = 'curator') AS is_curator
    FROM staff_accounts actor
    JOIN staff_role_assignments assignment
      ON assignment.staff_id = actor.id
     AND assignment.revoked_at IS NULL
    JOIN staff_roles role ON role.id = assignment.role_id
    WHERE actor.id = $1
      AND actor.account_status = 'active'
    GROUP BY actor.id
)
SELECT student.id,
       student.display_name,
       student.staff_label,
       student.preferred_name,
       student.telegram_username,
       student.registered_at
FROM students student
CROSS JOIN actor_scope
WHERE actor_scope.is_admin
   OR (
       actor_scope.is_curator
       AND EXISTS (
           SELECT 1
           FROM student_curator_assignments assignment
           WHERE assignment.student_id = student.id
             AND assignment.curator_staff_id = actor_scope.id
             AND assignment.status = 'active'
       )
   )
ORDER BY student.registered_at DESC, student.id DESC
LIMIT 5
`

func (r *StaffManagementRepository) loadDashboardRecentRegistrations(
	ctx context.Context,
	tx pgx.Tx,
	actorID int64,
) ([]domain.DashboardRecentRegistration, error) {
	rows, err := tx.Query(ctx, dashboardRecentRegistrationsQuery, actorID)
	if err != nil {
		return nil, mapDatabaseError("получить последние регистрации кабинета", err)
	}
	defer rows.Close()

	registrations := make([]domain.DashboardRecentRegistration, 0, 5)
	for rows.Next() {
		var registration domain.DashboardRecentRegistration
		var staffLabel, preferredName, telegramUsername pgtype.Text
		if err := rows.Scan(
			&registration.ID,
			&registration.DisplayName,
			&staffLabel,
			&preferredName,
			&telegramUsername,
			&registration.RegisteredAt,
		); err != nil {
			return nil, mapDatabaseError("прочитать последнюю регистрацию кабинета", err)
		}
		if staffLabel.Valid {
			value := staffLabel.String
			registration.StaffLabel = &value
		}
		if preferredName.Valid {
			value := preferredName.String
			registration.PreferredName = &value
		}
		if telegramUsername.Valid {
			value := telegramUsername.String
			registration.TelegramUsername = &value
		}
		registrations = append(registrations, registration)
	}
	if err := rows.Err(); err != nil {
		return nil, mapDatabaseError("обойти последние регистрации кабинета", err)
	}
	return registrations, nil
}
