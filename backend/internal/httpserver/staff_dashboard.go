package httpserver

import (
	"context"
	"net/http"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

type staffDashboardStatisticsAPI interface {
	GetDashboardStatistics(context.Context, int64, string) (domain.DashboardStatistics, error)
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

	statistics, err := api.GetDashboardStatistics(
		r.Context(),
		identity.StaffID,
		r.URL.Query().Get("timezone"),
	)
	if err != nil {
		h.writeAPIError(w, err, "получить статистику главной страницы")
		return
	}
	writeJSON(w, http.StatusOK, statistics)
}
