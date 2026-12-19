package service

import (
	"context"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

const defaultDashboardTimezone = "UTC"

type dashboardStatisticsStore interface {
	GetDashboardStatistics(context.Context, int64, time.Time, string) (domain.DashboardStatistics, error)
}

// GetDashboardStatistics расширяет StaffManagementService необязательной возможностью.
// Это сохраняет существующие интерфейсы и не требует менять цепочку HTTP-конструкторов.
func (s *StaffManagementService) GetDashboardStatistics(
	ctx context.Context,
	actorID int64,
	timezone string,
) (domain.DashboardStatistics, error) {
	if actorID <= 0 {
		return domain.DashboardStatistics{}, domain.ErrInvalidInput
	}
	if s == nil || s.store == nil {
		return domain.DashboardStatistics{}, domain.ErrInvalidState
	}

	timezone = strings.TrimSpace(timezone)
	if timezone == "" {
		timezone = defaultDashboardTimezone
	}
	if len(timezone) > 64 {
		return domain.DashboardStatistics{}, domain.ErrInvalidInput
	}
	location, err := time.LoadLocation(timezone)
	if err != nil {
		return domain.DashboardStatistics{}, domain.ErrInvalidInput
	}

	store, ok := s.store.(dashboardStatisticsStore)
	if !ok {
		return domain.DashboardStatistics{}, domain.ErrInvalidState
	}

	now := time.Now().In(location)
	statistics, err := store.GetDashboardStatistics(ctx, actorID, now, timezone)
	if err != nil {
		return domain.DashboardStatistics{}, err
	}
	statistics.GeneratedAt = now
	statistics.Timezone = timezone
	return statistics, nil
}
