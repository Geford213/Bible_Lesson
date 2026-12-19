package httpserver

import (
	"context"
	"net/http"
	"strconv"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

type staffDashboardStatisticsAPI interface {
	GetDashboardStatisticsForPeriod(context.Context, int64, string, int) (domain.DashboardStatistics, error)
}

func (h handlers) staffDashboardStatistics(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)

	identity, ok := r.Context().Value(staffSessionContextKey{}).(domain.StaffSessionIdentity)
	if !ok || identity.StaffID <= 0 {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}

	api, ok := h.management.(staffDashboardStatisticsAPI)
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "dashboard_statistics_unavailable"})
		return
	}

	periodDays := domain.DefaultDashboardCuratorPerformancePeriodDays
	if rawPeriod := r.URL.Query().Get("curator_period_days"); rawPeriod != "" {
		parsedPeriod, parseErr := strconv.Atoi(rawPeriod)
		if parseErr != nil {
			h.writeAPIError(w, domain.ErrInvalidInput, "проверить период статистики кураторов")
			return
		}
		periodDays = parsedPeriod
	}

	statistics, err := api.GetDashboardStatisticsForPeriod(
		r.Context(),
		identity.StaffID,
		r.URL.Query().Get("timezone"),
		periodDays,
	)
	if err != nil {
		h.writeAPIError(w, err, "получить статистику главной страницы")
		return
	}
	writeJSON(w, http.StatusOK, statistics)
}
