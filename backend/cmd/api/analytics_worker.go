package main

import (
	"context"
	"log/slog"
	"time"

	analyticsapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/analytics/api"
)

const analyticsWorkerBatchSize = 250

func startAnalyticsWorker(
	ctx context.Context,
	module analyticsapi.Analytics,
	logger *slog.Logger,
) chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		if module == nil {
			logger.Warn("Analytics worker is disabled: module is not composed")
			return
		}
		logger.Info("Analytics outbox worker started", "batch_size", analyticsWorkerBatchSize)
		for {
			processed, err := module.ProcessPendingEvents(ctx, analyticsWorkerBatchSize)
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				logger.Error("Analytics outbox batch failed; events remain pending", "error", err)
				if !waitAnalyticsWorker(ctx, 3*time.Second) {
					return
				}
				continue
			}
			if processed > 0 {
				continue
			}
			if !waitAnalyticsWorker(ctx, time.Second) {
				return
			}
		}
	}()
	return done
}

func waitAnalyticsWorker(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
