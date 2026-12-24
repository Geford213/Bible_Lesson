package main

import (
	"fmt"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/database"
	analyticspostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/analytics/adapters/postgres"
	analyticsapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/analytics/api"
	analyticsapp "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/analytics/application"
)

func newAnalyticsModule(pools *database.Pools) (analyticsapi.Analytics, error) {
	if pools == nil || pools.System == nil {
		return nil, fmt.Errorf("Analytics requires the trusted system PostgreSQL pool")
	}
	store := analyticspostgres.NewEventStore(pools.System)
	module := analyticsapi.NewAnalytics(analyticsapp.NewProcessor(store))
	if module == nil {
		return nil, fmt.Errorf("Analytics composition is incomplete")
	}
	return module, nil
}
