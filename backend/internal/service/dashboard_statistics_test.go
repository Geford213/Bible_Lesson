package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

type dashboardStatisticsStoreStub struct {
	StaffManagementStore
	result   domain.DashboardStatistics
	err      error
	calls    int
	actorID  int64
	now      time.Time
	timezone string
}

func (s *dashboardStatisticsStoreStub) GetDashboardStatistics(
	_ context.Context,
	actorID int64,
	now time.Time,
	timezone string,
) (domain.DashboardStatistics, error) {
	s.calls++
	s.actorID, s.now, s.timezone = actorID, now, timezone
	return s.result, s.err
}

func TestGetDashboardStatisticsUsesRequestedTimezone(t *testing.T) {
	store := &dashboardStatisticsStoreStub{}
	management := NewStaffManagementService(store)

	got, err := management.GetDashboardStatistics(context.Background(), 42, " Europe/Amsterdam ")
	if err != nil {
		t.Fatalf("GetDashboardStatistics() error = %v", err)
	}
	if store.calls != 1 || store.actorID != 42 || store.timezone != "Europe/Amsterdam" {
		t.Fatalf("unexpected store call: %+v", store)
	}
	if store.now.IsZero() || store.now.Location().String() != "Europe/Amsterdam" {
		t.Fatalf("store received a time outside the requested timezone: %v", store.now)
	}
	if got.Timezone != "Europe/Amsterdam" || got.GeneratedAt.IsZero() ||
		got.GeneratedAt.Location().String() != "Europe/Amsterdam" {
		t.Fatalf("response is missing the requested timezone metadata: %+v", got)
	}
}

func TestGetDashboardStatisticsDefaultsToUTC(t *testing.T) {
	store := &dashboardStatisticsStoreStub{}
	management := NewStaffManagementService(store)

	got, err := management.GetDashboardStatistics(context.Background(), 7, "")
	if err != nil {
		t.Fatalf("GetDashboardStatistics() error = %v", err)
	}
	if store.calls != 1 || store.timezone != defaultDashboardTimezone ||
		got.Timezone != defaultDashboardTimezone || got.GeneratedAt.Location().String() != "UTC" {
		t.Fatalf("empty timezone should use UTC: store=%+v response=%+v", store, got)
	}
}

func TestGetDashboardStatisticsRejectsInvalidInputAndTimezone(t *testing.T) {
	store := &dashboardStatisticsStoreStub{}
	management := NewStaffManagementService(store)

	tests := []struct {
		name     string
		actorID  int64
		timezone string
	}{
		{name: "missing actor", actorID: 0, timezone: "UTC"},
		{name: "unknown timezone", actorID: 1, timezone: "Mars/Olympus"},
		{name: "oversized timezone", actorID: 1, timezone: string(make([]byte, 65))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := management.GetDashboardStatistics(context.Background(), tt.actorID, tt.timezone)
			if !errors.Is(err, domain.ErrInvalidInput) {
				t.Fatalf("GetDashboardStatistics() error = %v, want ErrInvalidInput", err)
			}
		})
	}
	if store.calls != 0 {
		t.Fatalf("invalid requests reached the repository %d times", store.calls)
	}
}

func TestGetDashboardStatisticsPropagatesRepositoryError(t *testing.T) {
	wantErr := errors.New("database unavailable")
	store := &dashboardStatisticsStoreStub{err: wantErr}
	management := NewStaffManagementService(store)

	_, err := management.GetDashboardStatistics(context.Background(), 5, "UTC")
	if !errors.Is(err, wantErr) {
		t.Fatalf("GetDashboardStatistics() error = %v, want %v", err, wantErr)
	}
}
