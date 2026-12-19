package repository

import (
	"context"
	"errors"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

const dashboardStatisticsQuery = `WITH actor_scope AS (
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
),
local_clock AS (
    SELECT $2::timestamptz AT TIME ZONE $3::text AS local_now
),
calendar_periods AS (
    SELECT date_trunc('day', local_now) AS today_start,
           date_trunc('week', local_now) AS week_start,
           date_trunc('month', local_now) AS month_start,
           date_trunc('year', local_now) AS year_start
    FROM local_clock
),
period_bounds AS (
    SELECT today_start AT TIME ZONE $3::text AS today_start,
           (today_start + interval '1 day') AT TIME ZONE $3::text AS today_end,
           week_start AT TIME ZONE $3::text AS week_start,
           (week_start + interval '1 week') AT TIME ZONE $3::text AS week_end,
           month_start AT TIME ZONE $3::text AS month_start,
           (month_start + interval '1 month') AT TIME ZONE $3::text AS month_end,
           year_start AT TIME ZONE $3::text AS year_start,
           (year_start + interval '1 year') AT TIME ZONE $3::text AS year_end
    FROM calendar_periods
),
visible_students AS (
    SELECT student.account_status, student.registered_at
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
)
SELECT
    CASE WHEN actor_scope.is_admin THEN 'global' ELSE 'assigned_students' END,
    student_stats.total,
    student_stats.active,
    student_stats.inactive,
    student_stats.blocked,
    student_stats.registered_today,
    student_stats.registered_week,
    student_stats.registered_month,
    student_stats.registered_year,
    CASE WHEN actor_scope.is_admin THEN (
        SELECT count(DISTINCT staff.id)
        FROM staff_accounts staff
        JOIN staff_role_assignments assignment
          ON assignment.staff_id = staff.id
         AND assignment.revoked_at IS NULL
        JOIN staff_roles role
          ON role.id = assignment.role_id
         AND role.role_code = 'curator'
    ) ELSE NULL::bigint END,
    CASE WHEN actor_scope.is_admin THEN (
        SELECT count(DISTINCT staff.id)
        FROM staff_accounts staff
        JOIN staff_role_assignments assignment
          ON assignment.staff_id = staff.id
         AND assignment.revoked_at IS NULL
        JOIN staff_roles role
          ON role.id = assignment.role_id
         AND role.role_code = 'curator'
        WHERE staff.account_status = 'active'
    ) ELSE NULL::bigint END,
    CASE WHEN actor_scope.is_admin THEN (
        SELECT count(DISTINCT staff.id)
        FROM staff_accounts staff
        JOIN staff_role_assignments assignment
          ON assignment.staff_id = staff.id
         AND assignment.revoked_at IS NULL
        JOIN staff_roles role
          ON role.id = assignment.role_id
         AND role.role_code = 'curator'
        WHERE staff.account_status <> 'active'
    ) ELSE NULL::bigint END
FROM actor_scope
CROSS JOIN period_bounds
CROSS JOIN LATERAL (
    SELECT count(*) AS total,
           count(*) FILTER (WHERE account_status = 'active') AS active,
           count(*) FILTER (WHERE account_status = 'inactive') AS inactive,
           count(*) FILTER (WHERE account_status = 'blocked') AS blocked,
           count(*) FILTER (
               WHERE registered_at >= period_bounds.today_start
                 AND registered_at < period_bounds.today_end
           ) AS registered_today,
           count(*) FILTER (
               WHERE registered_at >= period_bounds.week_start
                 AND registered_at < period_bounds.week_end
           ) AS registered_week,
           count(*) FILTER (
               WHERE registered_at >= period_bounds.month_start
                 AND registered_at < period_bounds.month_end
           ) AS registered_month,
           count(*) FILTER (
               WHERE registered_at >= period_bounds.year_start
                 AND registered_at < period_bounds.year_end
           ) AS registered_year
    FROM visible_students
) AS student_stats
`

// GetDashboardStatistics выполняет агрегирование на стороне PostgreSQL.
// Администратор получает глобальные показатели, куратор — только своих активных назначений.
func (r *StaffManagementRepository) GetDashboardStatistics(
	ctx context.Context,
	actorID int64,
	now time.Time,
	timezone string,
) (domain.DashboardStatistics, error) {
	return r.GetDashboardStatisticsForPeriod(
		ctx, actorID, now, timezone, domain.DefaultDashboardCuratorPerformancePeriodDays,
	)
}

func (r *StaffManagementRepository) GetDashboardStatisticsForPeriod(
	ctx context.Context,
	actorID int64,
	now time.Time,
	timezone string,
	periodDays int,
) (domain.DashboardStatistics, error) {
	if r == nil || r.pool == nil || actorID <= 0 || now.IsZero() || timezone == "" ||
		!domain.IsValidDashboardCuratorPerformancePeriodDays(periodDays) {
		return domain.DashboardStatistics{}, ErrInvalidInput
	}

	// All cards, charts and progress rings use one repeatable-read snapshot.
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{
		IsoLevel:   pgx.RepeatableRead,
		AccessMode: pgx.ReadOnly,
	})
	if err != nil {
		return domain.DashboardStatistics{}, mapDatabaseError("начать чтение статистики кабинета", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var statistics domain.DashboardStatistics
	statistics.CuratorPerformancePeriodDays = periodDays
	var curatorTotal, curatorActive, curatorInactive pgtype.Int8
	err = tx.QueryRow(ctx, dashboardStatisticsQuery, actorID, now, timezone).Scan(
		&statistics.Scope,
		&statistics.Participants.Total,
		&statistics.Participants.Active,
		&statistics.Participants.Inactive,
		&statistics.Participants.Blocked,
		&statistics.Registrations.Today,
		&statistics.Registrations.Week,
		&statistics.Registrations.Month,
		&statistics.Registrations.Year,
		&curatorTotal,
		&curatorActive,
		&curatorInactive,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.DashboardStatistics{}, domain.ErrInvalidState
	}
	if err != nil {
		return domain.DashboardStatistics{}, mapDatabaseError("получить агрегированную статистику кабинета", err)
	}

	if curatorTotal.Valid {
		statistics.Curators = &domain.DashboardCuratorCounts{
			Total:    curatorTotal.Int64,
			Active:   curatorActive.Int64,
			Inactive: curatorInactive.Int64,
		}
	}
	if err := r.loadDashboardRegistrationSeries(ctx, tx, actorID, now, timezone, &statistics.RegistrationSeries); err != nil {
		return domain.DashboardStatistics{}, err
	}
	if err := r.loadDashboardLearningAnalytics(ctx, tx, actorID, &statistics); err != nil {
		return domain.DashboardStatistics{}, err
	}
	if err := r.loadDashboardLessonCompletionSeries(ctx, tx, actorID, now, timezone, &statistics); err != nil {
		return domain.DashboardStatistics{}, err
	}
	if statistics.Scope == "global" {
		if err := r.loadDashboardCuratorPerformance(ctx, tx, actorID, now, periodDays, &statistics); err != nil {
			return domain.DashboardStatistics{}, err
		}
	}
	statistics.RecentRegistrations, err = r.loadDashboardRecentRegistrations(ctx, tx, actorID)
	if err != nil {
		return domain.DashboardStatistics{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.DashboardStatistics{}, mapDatabaseError("завершить чтение статистики кабинета", err)
	}
	return statistics, nil
}
