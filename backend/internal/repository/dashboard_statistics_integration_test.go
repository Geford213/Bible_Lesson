package repository

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

func TestDashboardStatisticsAreRoleScopedAndTimezoneAware(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	location, err := time.LoadLocation("Europe/Amsterdam")
	if err != nil {
		t.Fatalf("load test timezone: %v", err)
	}
	now := time.Date(2026, time.December, 19, 15, 0, 0, 0, location)
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())

	var existingCuratorTotal, existingCuratorActive, existingCuratorInactive int64
	if err := pool.QueryRow(ctx, `
		SELECT count(DISTINCT staff.id),
		       count(DISTINCT staff.id) FILTER (WHERE staff.account_status = 'active'),
		       count(DISTINCT staff.id) FILTER (WHERE staff.account_status <> 'active')
		FROM staff_accounts staff
		JOIN staff_role_assignments assignment
		  ON assignment.staff_id = staff.id AND assignment.revoked_at IS NULL
		JOIN staff_roles role
		  ON role.id = assignment.role_id AND role.role_code = 'curator'
	`).Scan(&existingCuratorTotal, &existingCuratorActive, &existingCuratorInactive); err != nil {
		t.Fatalf("capture existing curator counts: %v", err)
	}

	createStaff := func(name, email, status string) int64 {
		t.Helper()
		var id int64
		err := pool.QueryRow(ctx, "INSERT INTO staff_accounts (display_name, email, account_status) VALUES ($1, $2, $3) RETURNING id", name, email, status).Scan(&id)
		if err != nil {
			t.Fatalf("create test staff %s: %v", email, err)
		}
		return id
	}
	adminID := createStaff("dashboard-admin", "dashboard-admin-"+suffix+"@example.test", "active")
	curatorID := createStaff("dashboard-curator", "dashboard-curator-"+suffix+"@example.test", "active")
	inactiveCuratorID := createStaff("dashboard-inactive-curator", "dashboard-inactive-"+suffix+"@example.test", "inactive")

	var adminRoleID, curatorRoleID int64
	if err := pool.QueryRow(ctx, "SELECT id FROM staff_roles WHERE role_code = 'administrator'").Scan(&adminRoleID); err != nil {
		t.Fatalf("load administrator role: %v", err)
	}
	if err := pool.QueryRow(ctx, "SELECT id FROM staff_roles WHERE role_code = 'curator'").Scan(&curatorRoleID); err != nil {
		t.Fatalf("load curator role: %v", err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO staff_role_assignments (staff_id, role_id, granted_by_staff_id) VALUES ($1, $2, NULL), ($3, $4, $1), ($5, $4, $1)", adminID, adminRoleID, curatorID, curatorRoleID, inactiveCuratorID); err != nil {
		t.Fatalf("assign test staff roles: %v", err)
	}

	telegramBase := time.Now().UnixNano()
	type testStudent struct{ id int64 }
	createStudent := func(offset int64, name, status string, registeredAt time.Time) testStudent {
		t.Helper()
		var id int64
		err := pool.QueryRow(ctx, "INSERT INTO students (telegram_id, display_name, account_status, registered_at) VALUES ($1, $2, $3, $4) RETURNING id", telegramBase+offset, name, status, registeredAt).Scan(&id)
		if err != nil {
			t.Fatalf("create test student %s: %v", name, err)
		}
		return testStudent{id: id}
	}
	studentToday := createStudent(1, "dashboard-today", "active", time.Date(2026, 12, 19, 10, 0, 0, 0, location))
	studentWeek := createStudent(2, "dashboard-week", "inactive", time.Date(2026, 12, 16, 10, 0, 0, 0, location))
	studentMonth := createStudent(3, "dashboard-month", "blocked", time.Date(2026, 12, 5, 10, 0, 0, 0, location))
	studentYear := createStudent(4, "dashboard-year", "active", time.Date(2026, 10, 10, 10, 0, 0, 0, location))
	studentIDs := []int64{studentToday.id, studentWeek.id, studentMonth.id, studentYear.id}
	staffIDs := []int64{adminID, curatorID, inactiveCuratorID}

	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cleanupCancel()
		if _, err := pool.Exec(cleanupCtx, "DELETE FROM student_curator_assignments WHERE student_id = ANY($1::bigint[])", studentIDs); err != nil {
			t.Errorf("cleanup test curator assignments: %v", err)
		}
		if _, err := pool.Exec(cleanupCtx, "DELETE FROM students WHERE id = ANY($1::bigint[])", studentIDs); err != nil {
			t.Errorf("cleanup test students: %v", err)
		}
		if _, err := pool.Exec(cleanupCtx, "DELETE FROM staff_role_assignments WHERE staff_id = ANY($1::bigint[])", staffIDs); err != nil {
			t.Errorf("cleanup test staff roles: %v", err)
		}
		if _, err := pool.Exec(cleanupCtx, "DELETE FROM staff_accounts WHERE id = ANY($1::bigint[])", staffIDs); err != nil {
			t.Errorf("cleanup test staff accounts: %v", err)
		}
	})

	if _, err := pool.Exec(ctx, "INSERT INTO student_curator_assignments (student_id, curator_staff_id, assigned_by_staff_id) VALUES ($1, $3, $4), ($2, $3, $4), ($5, $6, $4)", studentToday.id, studentWeek.id, curatorID, adminID, studentMonth.id, inactiveCuratorID); err != nil {
		t.Fatalf("create current student/curator assignments: %v", err)
	}

	repository := NewStaffManagementRepository(pool)
	adminStats, err := repository.GetDashboardStatistics(ctx, adminID, now, "Europe/Amsterdam")
	if err != nil {
		t.Fatalf("get administrator dashboard statistics: %v", err)
	}
	if adminStats.Scope != "global" || adminStats.Participants.Total != 4 ||
		adminStats.Participants.Active != 2 || adminStats.Participants.Inactive != 1 ||
		adminStats.Participants.Blocked != 1 {
		t.Fatalf("unexpected global participant counts: %+v", adminStats)
	}
	if adminStats.Registrations.Today != 1 || adminStats.Registrations.Week != 2 ||
		adminStats.Registrations.Month != 3 || adminStats.Registrations.Year != 4 {
		t.Fatalf("calendar-period registration counts are incorrect: %+v", adminStats.Registrations)
	}
	if adminStats.Curators == nil ||
		adminStats.Curators.Total != existingCuratorTotal+2 ||
		adminStats.Curators.Active != existingCuratorActive+1 ||
		adminStats.Curators.Inactive != existingCuratorInactive+1 {
		t.Fatalf("unexpected curator counts: got=%+v existing=(%d,%d,%d)",
			adminStats.Curators, existingCuratorTotal, existingCuratorActive, existingCuratorInactive)
	}

	curatorStats, err := repository.GetDashboardStatistics(ctx, curatorID, now, "Europe/Amsterdam")
	if err != nil {
		t.Fatalf("get curator dashboard statistics: %v", err)
	}
	if curatorStats.Scope != "assigned_students" || curatorStats.Participants.Total != 2 ||
		curatorStats.Participants.Active != 1 || curatorStats.Participants.Inactive != 1 ||
		curatorStats.Participants.Blocked != 0 {
		t.Fatalf("curator saw data outside the current assignment scope: %+v", curatorStats)
	}
	if curatorStats.Registrations.Today != 1 || curatorStats.Registrations.Week != 2 ||
		curatorStats.Registrations.Month != 2 || curatorStats.Registrations.Year != 2 {
		t.Fatalf("curator registration counts are not assignment-scoped: %+v", curatorStats.Registrations)
	}
	if curatorStats.Curators != nil {
		t.Fatalf("curator received global curator counts: %+v", curatorStats.Curators)
	}

	_, err = repository.GetDashboardStatistics(ctx, 9223372036854770000, now, "Europe/Amsterdam")
	if !errors.Is(err, domain.ErrInvalidState) {
		t.Fatalf("unknown/non-staff actor error = %v, want ErrInvalidState", err)
	}
}
