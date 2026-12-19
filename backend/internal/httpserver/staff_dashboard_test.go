package httpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

type dashboardStatisticsManagementStub struct {
	StaffManagementAPI
	result     domain.DashboardStatistics
	calls      int
	actorID    int64
	timezone   string
	periodDays int
	err        error
}

func (s *dashboardStatisticsManagementStub) GetDashboardStatisticsForPeriod(
	_ context.Context,
	actorID int64,
	timezone string,
	periodDays int,
) (domain.DashboardStatistics, error) {
	s.calls++
	s.actorID, s.timezone, s.periodDays = actorID, timezone, periodDays
	result := s.result
	result.CuratorPerformancePeriodDays = periodDays
	return result, s.err
}

func newDashboardStatisticsHandler(identity domain.StaffSessionIdentity, management *dashboardStatisticsManagementStub) http.Handler {
	authAPI := &fakeStaffAuthAPI{authIdentity: identity}
	return NewHandlerWithStaffAuthAndAuthoringAndManagementAndLoginLimiterAndConversationsAndTelegramAndCourseLearningAndReferralLinks(
		fakePinger{}, testLogger(), nil, authAPI, nil, management,
		nil, nil, nil, nil, nil, nil, true,
	)
}

func TestStaffDashboardStatisticsEndpointReturnsAggregatedResponse(t *testing.T) {
	identity := domain.StaffSessionIdentity{
		StaffID: 91, DisplayName: "Admin", Email: "admin@example.test",
		Roles: []string{"administrator"}, ExpiresAt: time.Now().Add(time.Hour), MFAAuthenticated: true,
	}
	want := domain.DashboardStatistics{
		GeneratedAt:   time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC),
		Timezone:      "Europe/Amsterdam",
		Scope:         "global",
		Participants:  domain.DashboardParticipantCounts{Total: 12, Active: 10, Inactive: 1, Blocked: 1},
		Curators:      &domain.DashboardCuratorCounts{Total: 3, Active: 2, Inactive: 1},
		Registrations: domain.DashboardRegistrationCounts{Today: 2, Week: 4, Month: 6, Year: 8},
	}
	management := &dashboardStatisticsManagementStub{result: want}
	handler := newDashboardStatisticsHandler(identity, management)

	request := httptest.NewRequest(
		http.MethodGet,
		"https://staff.example.test/api/v1/staff/admin/dashboard/statistics?timezone=Europe%2FAmsterdam",
		nil,
	)
	request.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: strings.Repeat("S", 43)})
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", response.Code, response.Body.String())
	}
	if management.calls != 1 || management.actorID != identity.StaffID || management.timezone != "Europe/Amsterdam" {
		t.Fatalf("unexpected service call: %+v", management)
	}
	if response.Header().Get("Cache-Control") == "" {
		t.Fatal("dashboard statistics response must disable caching")
	}
	var got domain.DashboardStatistics
	if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if got.Scope != "global" || got.Participants.Total != 12 || got.Curators == nil ||
		got.Curators.Total != 3 || got.Registrations.Year != 8 || got.Timezone != "Europe/Amsterdam" {
		t.Fatalf("unexpected dashboard statistics response: %+v", got)
	}
}

func TestCuratorCanReadOnlyScopedDashboardStatisticsEndpoint(t *testing.T) {
	identity := domain.StaffSessionIdentity{
		StaffID: 92, DisplayName: "Curator", Email: "curator@example.test",
		Roles: []string{"curator"}, ExpiresAt: time.Now().Add(time.Hour), MFAAuthenticated: true,
	}
	want := domain.DashboardStatistics{
		Timezone:      "UTC",
		Scope:         "assigned_students",
		Participants:  domain.DashboardParticipantCounts{Total: 2, Active: 1, Inactive: 1},
		Registrations: domain.DashboardRegistrationCounts{Today: 1, Week: 2, Month: 2, Year: 2},
	}
	management := &dashboardStatisticsManagementStub{result: want}
	handler := newDashboardStatisticsHandler(identity, management)

	request := httptest.NewRequest(http.MethodGet, "https://staff.example.test/api/v1/staff/admin/dashboard/statistics", nil)
	request.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: strings.Repeat("S", 43)})
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 for curator read; body=%s", response.Code, response.Body.String())
	}
	if management.calls != 1 || management.actorID != identity.StaffID {
		t.Fatalf("curator request did not reach scoped statistics service: %+v", management)
	}
	var got domain.DashboardStatistics
	if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if got.Scope != "assigned_students" || got.Participants.Total != 2 || got.Curators != nil {
		t.Fatalf("curator response must not contain global curator statistics: %+v", got)
	}
}

func TestStaffWithoutDashboardRoleCannotReadStatistics(t *testing.T) {
	identity := domain.StaffSessionIdentity{
		StaffID: 93, DisplayName: "Other", Email: "other@example.test",
		Roles: []string{"content_editor"}, ExpiresAt: time.Now().Add(time.Hour), MFAAuthenticated: true,
	}
	management := &dashboardStatisticsManagementStub{}
	handler := newDashboardStatisticsHandler(identity, management)

	request := httptest.NewRequest(http.MethodGet, "https://staff.example.test/api/v1/staff/admin/dashboard/statistics", nil)
	request.AddCookie(&http.Cookie{Name: staffSessionCookieName, Value: strings.Repeat("S", 43)})
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	if response.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403; body=%s", response.Code, response.Body.String())
	}
	if management.calls != 0 {
		t.Fatalf("unauthorized staff reached dashboard service %d times", management.calls)
	}
}
