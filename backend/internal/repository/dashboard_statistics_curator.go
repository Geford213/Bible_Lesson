package repository

import (
	"context"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

func (r *StaffManagementRepository) loadDashboardCuratorPerformance(
	ctx context.Context,
	tx pgx.Tx,
	actorID int64,
	now time.Time,
	periodDays int,
	statistics *domain.DashboardStatistics,
) error {
	rows, err := tx.Query(ctx, dashboardCuratorPerformanceQuery, actorID, now, periodDays)
	if err != nil {
		return mapDatabaseError("получить показатели работы кураторов", err)
	}
	defer rows.Close()

	statistics.CuratorPerformance = make([]domain.DashboardCuratorPerformanceItem, 0)
	for rows.Next() {
		var item domain.DashboardCuratorPerformanceItem
		var medianReviewHours pgtype.Float8
		if err := rows.Scan(
			&item.CuratorStaffID,
			&item.DisplayName,
			&item.ActiveStudents,
			&item.ReviewsCount,
			&item.ApprovedReviews,
			&item.RevisionRequests,
			&medianReviewHours,
		); err != nil {
			return mapDatabaseError("прочитать показатели куратора", err)
		}
		if medianReviewHours.Valid {
			value := medianReviewHours.Float64
			item.MedianReviewHours = &value
		}
		statistics.CuratorPerformance = append(statistics.CuratorPerformance, item)
	}
	if err := rows.Err(); err != nil {
		return mapDatabaseError("обойти показатели кураторов", err)
	}
	return nil
}
