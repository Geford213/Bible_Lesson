package repository

import (
	"context"
	"fmt"
	"sort"
	"time"

	models "github.com/Quantum103/Tele_arch/user-service/internal/models"
)

func (r *StaffManagementRepository) GetDashboardIdentityStatistics(
	ctx context.Context,
	staffID int64,
	timezone string,
	curatorPeriodDays int,
) (models.DashboardIdentitySnapshot, error) {
	if r == nil || r.pool == nil || staffID <= 0 {
		return models.DashboardIdentitySnapshot{}, ErrInvalidInput
	}
	if timezone == "" {
		timezone = "UTC"
	}
	location, err := time.LoadLocation(timezone)
	if err != nil {
		return models.DashboardIdentitySnapshot{}, ErrInvalidInput
	}
	if curatorPeriodDays == 0 {
		curatorPeriodDays = 30
	}
	if curatorPeriodDays != 7 && curatorPeriodDays != 30 && curatorPeriodDays != 90 {
		return models.DashboardIdentitySnapshot{}, ErrInvalidInput
	}

	students, err := r.ListStudentsForStaff(ctx, staffID)
	if err != nil {
		return models.DashboardIdentitySnapshot{}, err
	}
	var isAdministrator bool
	if err := r.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM "user".staff_accounts staff
			JOIN "user".staff_role_assignments assignment
			  ON assignment.staff_id = staff.id AND assignment.revoked_at IS NULL
			JOIN "user".staff_roles role ON role.id = assignment.role_id AND role.role_code = 'administrator'
			WHERE staff.id = $1 AND staff.account_status = 'active'
		)
	`, staffID).Scan(&isAdministrator); err != nil {
		return models.DashboardIdentitySnapshot{}, mapDatabaseError("check dashboard scope", err)
	}

	now := time.Now().In(location)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, location)
	weekStart := today.AddDate(0, 0, -((int(today.Weekday()) + 6) % 7))
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, location)
	yearStart := time.Date(now.Year(), time.January, 1, 0, 0, 0, 0, location)

	snapshot := models.DashboardIdentitySnapshot{
		StudentIDs: make([]int64, 0, len(students)),
	}
	stats := models.DashboardIdentityStatistics{
		GeneratedAt: now.UTC(),
		Timezone: timezone,
		Scope: "assigned_students",
		CuratorPerformancePeriodDays: curatorPeriodDays,
		LessonCompletionSeries: []models.DashboardLessonCompletionBucket{},
		RecentRegistrations: []models.DashboardRecentRegistration{},
	}
	if isAdministrator {
		stats.Scope = "global"
	}
	statusCounts := map[string]int64{"active": 0, "inactive": 0, "blocked": 0}
	modeCounts := map[string]int64{"choice": 0, "curator_only": 0}
	curatorCounts := make(map[int64]struct {
		Name string
		Count int64
	})
	assignmentCounts := map[string]int64{"unassigned": 0}
	recent := append([]models.AdminStudent(nil), students...)
	sort.Slice(recent, func(i, j int) bool {
		return recent[i].RegisteredAt.After(recent[j].RegisteredAt)
	})
	if len(recent) > 10 {
		recent = recent[:10]
	}
	for _, student := range recent {
		stats.RecentRegistrations = append(stats.RecentRegistrations, models.DashboardRecentRegistration{
			ID: student.ID,
			DisplayName: student.DisplayName,
			StaffLabel: student.StaffLabel,
			PreferredName: student.PreferredName,
			TelegramUsername: student.TelegramUsername,
			RegisteredAt: student.RegisteredAt,
		})
	}

	for _, student := range students {
		snapshot.StudentIDs = append(snapshot.StudentIDs, student.ID)
		stats.Participants.Total++
		statusCounts[student.AccountStatus]++
		switch student.AccountStatus {
		case "active":
			stats.Participants.Active++
		case "inactive":
			stats.Participants.Inactive++
		case "blocked":
			stats.Participants.Blocked++
		}
		mode := student.CourseModePolicy
		if mode != "curator_only" {
			mode = "choice"
		}
		modeCounts[mode]++

		if student.CuratorStaffID != nil && *student.CuratorStaffID > 0 {
			key := fmt.Sprintf("curator:%d", *student.CuratorStaffID)
			item := curatorCounts[*student.CuratorStaffID]
			item.Name = "Куратор"
			if student.CuratorDisplayName != nil && *student.CuratorDisplayName != "" {
				item.Name = *student.CuratorDisplayName
			}
			item.Count++
			curatorCounts[*student.CuratorStaffID] = item
			assignmentCounts[key]++
		} else {
			assignmentCounts["unassigned"]++
		}

		registered := student.RegisteredAt.In(location)
		if !registered.Before(today) {
			stats.Registrations.Today++
		}
		if !registered.Before(weekStart) {
			stats.Registrations.Week++
		}
		if !registered.Before(monthStart) {
			stats.Registrations.Month++
		}
		if !registered.Before(yearStart) {
			stats.Registrations.Year++
		}
	}
	stats.Distributions.ParticipantStatus = distribution(statusCounts, map[string]string{
		"active": "Активные", "inactive": "Неактивные", "blocked": "Заблокированные",
	})
	stats.Distributions.CourseModes = distribution(modeCounts, map[string]string{
		"choice": "Выбор режима", "curator_only": "С куратором",
	})
	stats.Distributions.LearningActivity = []models.DashboardDistributionItem{}
	if isAdministrator {
		var counts models.DashboardCuratorCounts
		err := r.pool.QueryRow(withSystemAccess(ctx), `
			SELECT count(*) FILTER (WHERE staff.account_status = 'active'),
			       count(*) FILTER (WHERE staff.account_status <> 'active'),
			       count(*)
			FROM (
				SELECT DISTINCT account.id, account.account_status
				FROM "user".staff_accounts account
				JOIN "user".staff_role_assignments assignment ON assignment.staff_id = account.id AND assignment.revoked_at IS NULL
				JOIN "user".staff_roles role ON role.id = assignment.role_id AND role.role_code = 'curator'
			) staff
		`).Scan(&counts.Active, &counts.Inactive, &counts.Total)
		if err != nil {
			return models.DashboardIdentitySnapshot{}, mapDatabaseError("count curators for dashboard", err)
		}
		stats.Curators = &counts
		assignmentLabels := map[string]string{"unassigned": "Без куратора"}
		for curatorID, item := range curatorCounts {
			assignmentLabels[fmt.Sprintf("curator:%d", curatorID)] = item.Name
		}
		stats.Distributions.CuratorAssignments = distribution(assignmentCounts, assignmentLabels)
	}

	stats.RegistrationSeries = models.DashboardRegistrationSeries{
		Day: make([]models.DashboardRegistrationBucket, 0, 24),
		Week: make([]models.DashboardRegistrationBucket, 0, 7),
		Month: make([]models.DashboardRegistrationBucket, 0, 30),
		Year: make([]models.DashboardRegistrationBucket, 0, 12),
	}
	for hour := 0; hour < 24; hour++ {
		start := today.Add(time.Duration(hour) * time.Hour)
		end := start.Add(time.Hour)
		stats.RegistrationSeries.Day = append(stats.RegistrationSeries.Day, models.DashboardRegistrationBucket{
			Key: start.Format("2006-01-02T15"), Label: start.Format("15:00"),
			Title: start.Format("02 Jan, 15:00"), Count: countRegistrations(students, start, end, location),
		})
	}
	for days := 6; days >= 0; days-- {
		start := today.AddDate(0, 0, -days)
		end := start.AddDate(0, 0, 1)
		stats.RegistrationSeries.Week = append(stats.RegistrationSeries.Week, models.DashboardRegistrationBucket{
			Key: start.Format("2006-01-02"), Label: start.Format("Mon"),
			Title: start.Format("02 Jan 2006"), Count: countRegistrations(students, start, end, location),
		})
	}
	for days := 29; days >= 0; days-- {
		start := today.AddDate(0, 0, -days)
		end := start.AddDate(0, 0, 1)
		stats.RegistrationSeries.Month = append(stats.RegistrationSeries.Month, models.DashboardRegistrationBucket{
			Key: start.Format("2006-01-02"), Label: start.Format("02 Jan"),
			Title: start.Format("02 January 2006"), Count: countRegistrations(students, start, end, location),
		})
	}
	for months := 11; months >= 0; months-- {
		start := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, location).AddDate(0, -months, 0)
		end := start.AddDate(0, 1, 0)
		stats.RegistrationSeries.Year = append(stats.RegistrationSeries.Year, models.DashboardRegistrationBucket{
			Key: start.Format("2006-01"), Label: start.Format("Jan"),
			Title: start.Format("January 2006"), Count: countRegistrations(students, start, end, location),
		})
	}
	if stats.Distributions.CuratorAssignments == nil {
		stats.Distributions.CuratorAssignments = []models.DashboardDistributionItem{}
	}
	if stats.Distributions.ParticipantStatus == nil {
		stats.Distributions.ParticipantStatus = []models.DashboardDistributionItem{}
	}
	if stats.Distributions.CourseModes == nil {
		stats.Distributions.CourseModes = []models.DashboardDistributionItem{}
	}
	stats.CourseProgress.ByCourse = []models.DashboardCourseProgressItem{}
	stats.CuratorPerformance = []models.DashboardCuratorPerformanceItem{}
	snapshot.Statistics = stats
	return snapshot, nil
}

func countRegistrations(students []models.AdminStudent, start, end time.Time, location *time.Location) int64 {
	var count int64
	for _, student := range students {
		registered := student.RegisteredAt.In(location)
		if !registered.Before(start) && registered.Before(end) {
			count++
		}
	}
	return count
}

func distribution(counts map[string]int64, labels map[string]string) []models.DashboardDistributionItem {
	var total int64
	for _, count := range counts {
		total += count
	}
	keys := make([]string, 0, len(counts))
	for key := range counts {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	items := make([]models.DashboardDistributionItem, 0, len(keys))
	for _, key := range keys {
		count := counts[key]
		percentage := 0.0
		if total > 0 {
			percentage = float64(count) * 100 / float64(total)
		}
		label := labels[key]
		if label == "" {
			label = key
		}
		items = append(items, models.DashboardDistributionItem{Key:key,Label:label,Count:count,Percentage:percentage})
	}
	return items
}
