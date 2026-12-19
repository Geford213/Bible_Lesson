package httpserver

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

func TestStaffDashboardStatisticsEndpointSerializesRegistrationChartsDonutsAndCourseRings(t *testing.T) {
	identity := domain.StaffSessionIdentity{
		StaffID: 101, DisplayName: "Admin", Email: "admin@example.test",
		Roles: []string{"administrator"}, ExpiresAt: time.Now().Add(time.Hour), MFAAuthenticated: true,
	}
	medianReviewHours := 2.5
	want := domain.DashboardStatistics{
		GeneratedAt:   time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC),
		Timezone:      "Europe/Amsterdam",
		Scope:         "global",
		Participants:  domain.DashboardParticipantCounts{Total: 10, Active: 8, Inactive: 1, Blocked: 1},
		Curators:      &domain.DashboardCuratorCounts{Total: 2, Active: 2},
		Registrations: domain.DashboardRegistrationCounts{Today: 1, Week: 3, Month: 6, Year: 10},
		RegistrationSeries: domain.DashboardRegistrationSeries{
			Day:   []domain.DashboardRegistrationBucket{{Key: "00", Label: "00", Title: "00:00–04:00", Count: 1}},
			Week:  []domain.DashboardRegistrationBucket{{Key: "mon", Label: "Пн", Title: "Понедельник", Count: 2}},
			Month: []domain.DashboardRegistrationBucket{{Key: "1-7", Label: "1–7", Title: "1–7 числа месяца", Count: 3}},
			Year:  []domain.DashboardRegistrationBucket{{Key: "2026-01", Label: "Янв", Title: "Январь", Count: 1}},
		},
		Learning: domain.DashboardLearningSummary{
			ActiveParticipants: 4, NotLearningParticipants: 6,
			CompletedLessonParticipants: 3, CompletedCourseParticipants: 2,
		},
		Distributions: domain.DashboardDistributions{
			ParticipantStatus: []domain.DashboardDistributionItem{
				{Key: "active", Label: "Активные", Count: 8, Percentage: 80},
			},
			LearningActivity: []domain.DashboardDistributionItem{
				{Key: "learning", Label: "Есть активное обучение", Count: 4, Percentage: 40},
				{Key: "not_learning", Label: "Нет активного обучения", Count: 6, Percentage: 60},
			},
			CuratorAssignments: []domain.DashboardDistributionItem{
				{Key: "assigned", Label: "Назначен куратор", Count: 7, Percentage: 70},
				{Key: "unassigned", Label: "Не назначен", Count: 3, Percentage: 30},
			},
			CourseModes: []domain.DashboardDistributionItem{
				{Key: "ai", Label: "Самостоятельно", Count: 2, Percentage: 50},
				{Key: "curator", Label: "С куратором", Count: 2, Percentage: 50},
			},
		},
		LessonCompletionSeries: []domain.DashboardLessonCompletionBucket{
			{Key: "2026-12-19", Label: "19.12", Title: "19.12.2026", Count: 3},
		},
		CuratorPerformancePeriodDays: 7,
		CuratorPerformance: []domain.DashboardCuratorPerformanceItem{
			{
				CuratorStaffID: 202, DisplayName: "Curator One", ActiveStudents: 6,
				ReviewsCount: 12, ApprovedReviews: 9,
				RevisionRequests: 3, MedianReviewHours: &medianReviewHours,
			},
		},
		CourseProgress: domain.DashboardCourseProgress{
			Participants: 4, Courses: 2, TotalLessons: 12, CompletedLessons: 6, Percentage: 50,
			ByCourse: []domain.DashboardCourseProgressItem{
				{CourseID: 11, CourseTitle: "Основы веры", Participants: 3, TotalLessons: 8, CompletedLessons: 5, Percentage: 63},
			},
		},
		RecentRegistrations: []domain.DashboardRecentRegistration{
			{ID: 15, DisplayName: "Новый участник", RegisteredAt: time.Date(2026, 12, 19, 11, 0, 0, 0, time.UTC)},
		},
	}
	management := &dashboardStatisticsManagementStub{result: want}
	handler := newDashboardStatisticsHandler(identity, management)

	request := httptest.NewRequest(http.MethodGet,
		"https://staff.example.test/api/v1/staff/admin/dashboard/statistics?timezone=Europe%2FAmsterdam&curator_period_days=7", nil)
	request.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: strings.Repeat("S", 43)})
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	if management.periodDays != 7 {
		t.Fatalf("curator period = %d, want 7", management.periodDays)
	}
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", response.Code, response.Body.String())
	}
	var got domain.DashboardStatistics
	if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode analytics response: %v", err)
	}
	if got.Registrations.Today != 1 || len(got.RegistrationSeries.Week) != 1 ||
		got.RegistrationSeries.Week[0].Count != 2 {
		t.Fatalf("base registration contract or time series missing: %+v", got)
	}
	if got.Learning.ActiveParticipants != 4 ||
		len(got.Distributions.LearningActivity) != 2 ||
		len(got.Distributions.CuratorAssignments) != 2 {
		t.Fatalf("learning/distribution data missing: %+v", got)
	}
	if len(got.LessonCompletionSeries) != 1 || got.LessonCompletionSeries[0].Count != 3 {
		t.Fatalf("lesson completion time series missing: %+v", got.LessonCompletionSeries)
	}
	if len(got.CuratorPerformance) != 1 ||
		got.CuratorPerformancePeriodDays != 7 ||
		got.CuratorPerformance[0].ReviewsCount != 12 ||
		got.CuratorPerformance[0].MedianReviewHours == nil ||
		*got.CuratorPerformance[0].MedianReviewHours != 2.5 {
		t.Fatalf("curator performance data missing: %+v", got.CuratorPerformance)
	}
	if got.CourseProgress.Percentage != 50 ||
		len(got.CourseProgress.ByCourse) != 1 ||
		got.CourseProgress.ByCourse[0].CourseID != 11 {
		t.Fatalf("course progress/ring data missing: %+v", got.CourseProgress)
	}
	if len(got.RecentRegistrations) != 1 || got.RecentRegistrations[0].ID != 15 {
		t.Fatalf("latest registrations missing from the dashboard contract: %+v", got.RecentRegistrations)
	}
}


func TestStaffDashboardStatisticsRejectsNonNumericCuratorPeriod(t *testing.T) {
	identity := domain.StaffSessionIdentity{
		StaffID: 101, DisplayName: "Admin", Email: "admin@example.test",
		Roles: []string{"administrator"}, ExpiresAt: time.Now().Add(time.Hour), MFAAuthenticated: true,
	}
	management := &dashboardStatisticsManagementStub{}
	handler := newDashboardStatisticsHandler(identity, management)
	request := httptest.NewRequest(http.MethodGet,
		"https://staff.example.test/api/v1/staff/admin/dashboard/statistics?curator_period_days=thirty", nil)
	request.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: strings.Repeat("S", 43)})
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body=%s", response.Code, response.Body.String())
	}
	if management.calls != 0 {
		t.Fatalf("invalid period reached the dashboard service %d times", management.calls)
	}
}

func TestStaffDashboardStatisticsDefaultsCuratorPeriodToThirtyDays(t *testing.T) {
	identity := domain.StaffSessionIdentity{
		StaffID: 101, DisplayName: "Admin", Email: "admin@example.test",
		Roles: []string{"administrator"}, ExpiresAt: time.Now().Add(time.Hour), MFAAuthenticated: true,
	}
	management := &dashboardStatisticsManagementStub{}
	handler := newDashboardStatisticsHandler(identity, management)
	request := httptest.NewRequest(http.MethodGet,
		"https://staff.example.test/api/v1/staff/admin/dashboard/statistics?timezone=UTC", nil)
	request.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: strings.Repeat("S", 43)})
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", response.Code, response.Body.String())
	}
	if management.periodDays != domain.DefaultDashboardCuratorPerformancePeriodDays {
		t.Fatalf("default curator period = %d, want %d", management.periodDays,
			domain.DefaultDashboardCuratorPerformancePeriodDays)
	}
}
