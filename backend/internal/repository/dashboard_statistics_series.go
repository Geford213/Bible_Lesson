package repository

import (
	"context"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	"github.com/jackc/pgx/v5"
)

func (r *StaffManagementRepository) loadDashboardRegistrationSeries(
	ctx context.Context,
	tx pgx.Tx,
	actorID int64,
	now time.Time,
	timezone string,
	series *domain.DashboardRegistrationSeries,
) error {
	rows, err := tx.Query(ctx, dashboardRegistrationSeriesQuery, actorID, now, timezone)
	if err != nil {
		return mapDatabaseError("получить временные ряды регистраций", err)
	}
	defer rows.Close()

	series.Day = make([]domain.DashboardRegistrationBucket, 0, 6)
	series.Week = make([]domain.DashboardRegistrationBucket, 0, 7)
	series.Month = make([]domain.DashboardRegistrationBucket, 0, 5)
	series.Year = make([]domain.DashboardRegistrationBucket, 0, 12)

	for rows.Next() {
		var period string
		var bucket domain.DashboardRegistrationBucket
		if err := rows.Scan(&period, &bucket.Key, &bucket.Label, &bucket.Title, &bucket.Count); err != nil {
			return mapDatabaseError("прочитать корзину регистраций", err)
		}
		switch period {
		case "day":
			series.Day = append(series.Day, bucket)
		case "week":
			series.Week = append(series.Week, bucket)
		case "month":
			series.Month = append(series.Month, bucket)
		case "year":
			series.Year = append(series.Year, bucket)
		default:
			return ErrInvalidInput
		}
	}
	if err := rows.Err(); err != nil {
		return mapDatabaseError("обойти временные ряды регистраций", err)
	}
	if len(series.Day) != 6 || len(series.Week) != 7 || len(series.Month) != 5 || len(series.Year) != 12 {
		return ErrInvalidState
	}
	return nil
}

func (r *StaffManagementRepository) loadDashboardLessonCompletionSeries(
	ctx context.Context,
	tx pgx.Tx,
	actorID int64,
	now time.Time,
	timezone string,
	statistics *domain.DashboardStatistics,
) error {
	rows, err := tx.Query(ctx, dashboardLessonCompletionSeriesQuery, actorID, now, timezone)
	if err != nil {
		return mapDatabaseError("получить динамику завершения уроков", err)
	}
	defer rows.Close()

	statistics.LessonCompletionSeries = make([]domain.DashboardLessonCompletionBucket, 0, 14)
	for rows.Next() {
		var bucket domain.DashboardLessonCompletionBucket
		if err := rows.Scan(&bucket.Key, &bucket.Label, &bucket.Title, &bucket.Count); err != nil {
			return mapDatabaseError("прочитать динамику завершения уроков", err)
		}
		statistics.LessonCompletionSeries = append(statistics.LessonCompletionSeries, bucket)
	}
	if err := rows.Err(); err != nil {
		return mapDatabaseError("обойти динамику завершения уроков", err)
	}
	if len(statistics.LessonCompletionSeries) != 14 {
		return domain.ErrInvalidState
	}
	return nil
}
