package repository

import (
	"math"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

type dashboardDistributionValue struct {
	key   string
	label string
	count int64
}

func dashboardPercentage(count, total int64) float64 {
	if total <= 0 || count <= 0 {
		return 0
	}
	percentage := math.Round(float64(count)*1000/float64(total)) / 10
	if percentage > 100 {
		return 100
	}
	return percentage
}

func dashboardProgressPercentage(completed, total int64) int {
	if total <= 0 || completed <= 0 {
		return 0
	}
	percentage := int(math.Round(float64(completed) * 100 / float64(total)))
	if percentage > 100 {
		return 100
	}
	return percentage
}

func dashboardDistribution(total int64, values ...dashboardDistributionValue) []domain.DashboardDistributionItem {
	items := make([]domain.DashboardDistributionItem, 0, len(values))
	for _, value := range values {
		items = append(items, domain.DashboardDistributionItem{
			Key:        value.key,
			Label:      value.label,
			Count:      value.count,
			Percentage: dashboardPercentage(value.count, total),
		})
	}
	return items
}

func maxInt64(left, right int64) int64 {
	if left > right {
		return left
	}
	return right
}
