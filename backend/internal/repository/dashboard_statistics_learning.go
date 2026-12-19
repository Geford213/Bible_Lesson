package repository

import (
	"context"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

func (r *StaffManagementRepository) loadDashboardLearningAnalytics(
	ctx context.Context,
	tx pgx.Tx,
	actorID int64,
	statistics *domain.DashboardStatistics,
) error {
	rows, err := tx.Query(ctx, dashboardLearningAnalyticsQuery, actorID)
	if err != nil {
		return mapDatabaseError("получить аналитику обучения и прогресс курсов", err)
	}
	defer rows.Close()

	var totalStudents, assignedStudents, unassignedStudents int64
	var activeLessonParticipants, completedLessonParticipants, completedCourseParticipants int64
	var aiCourseRuns, curatorCourseRuns int64
	var progressParticipants, progressCourses, progressTotalLessons, progressCompletedLessons int64
	courseProgress := make([]domain.DashboardCourseProgressItem, 0)
	hasSummary := false

	for rows.Next() {
		hasSummary = true
		var courseID pgtype.Int8
		var courseTitle pgtype.Text
		var courseParticipants, courseTotalLessons, courseCompletedLessons pgtype.Int8
		if err := rows.Scan(
			&totalStudents,
			&assignedStudents,
			&unassignedStudents,
			&activeLessonParticipants,
			&completedLessonParticipants,
			&completedCourseParticipants,
			&aiCourseRuns,
			&curatorCourseRuns,
			&progressParticipants,
			&progressCourses,
			&progressTotalLessons,
			&progressCompletedLessons,
			&courseID,
			&courseTitle,
			&courseParticipants,
			&courseTotalLessons,
			&courseCompletedLessons,
		); err != nil {
			return mapDatabaseError("прочитать сводку прогресса курсов", err)
		}
		if courseID.Valid {
			courseProgress = append(courseProgress, domain.DashboardCourseProgressItem{
				CourseID:         courseID.Int64,
				CourseTitle:      courseTitle.String,
				Participants:     courseParticipants.Int64,
				TotalLessons:     courseTotalLessons.Int64,
				CompletedLessons: courseCompletedLessons.Int64,
				Percentage:       dashboardProgressPercentage(courseCompletedLessons.Int64, courseTotalLessons.Int64),
			})
		}
	}
	if err := rows.Err(); err != nil {
		return mapDatabaseError("обойти сводку прогресса курсов", err)
	}
	if !hasSummary {
		return domain.ErrInvalidState
	}

	statistics.Learning = domain.DashboardLearningSummary{
		ActiveParticipants:          activeLessonParticipants,
		NotLearningParticipants:     maxInt64(0, totalStudents-activeLessonParticipants),
		CompletedLessonParticipants: completedLessonParticipants,
		CompletedCourseParticipants: completedCourseParticipants,
	}
	statistics.Distributions.ParticipantStatus = dashboardDistribution(
		statistics.Participants.Total,
		dashboardDistributionValue{key: "active", label: "Активные", count: statistics.Participants.Active},
		dashboardDistributionValue{key: "inactive", label: "Неактивные", count: statistics.Participants.Inactive},
		dashboardDistributionValue{key: "blocked", label: "Заблокированные", count: statistics.Participants.Blocked},
	)
	statistics.Distributions.LearningActivity = dashboardDistribution(
		totalStudents,
		dashboardDistributionValue{key: "learning", label: "Есть активное обучение", count: activeLessonParticipants},
		dashboardDistributionValue{key: "not_learning", label: "Нет активного обучения", count: maxInt64(0, totalStudents-activeLessonParticipants)},
	)
	statistics.Distributions.CourseModes = dashboardDistribution(
		aiCourseRuns+curatorCourseRuns,
		dashboardDistributionValue{key: "ai", label: "Самостоятельно", count: aiCourseRuns},
		dashboardDistributionValue{key: "curator", label: "С куратором", count: curatorCourseRuns},
	)
	if statistics.Scope == "global" {
		statistics.Distributions.CuratorAssignments = dashboardDistribution(
			totalStudents,
			dashboardDistributionValue{key: "assigned", label: "Назначен куратор", count: assignedStudents},
			dashboardDistributionValue{key: "unassigned", label: "Не назначен", count: unassignedStudents},
		)
	}

	statistics.CourseProgress = domain.DashboardCourseProgress{
		Participants:     progressParticipants,
		Courses:          progressCourses,
		TotalLessons:     progressTotalLessons,
		CompletedLessons: progressCompletedLessons,
		Percentage:       dashboardProgressPercentage(progressCompletedLessons, progressTotalLessons),
		ByCourse:         courseProgress,
	}
	return nil
}
