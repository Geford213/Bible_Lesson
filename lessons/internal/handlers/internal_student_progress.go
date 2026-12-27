package handlers

import (
	"context"
	"net/http"

	"github.com/Quantum103/Tele_arch/lessons/internal/domain"
)

type studentProgressSummariesAPI interface {
	GetStudentProgressSummaries(context.Context, []int64) ([]domain.StudentProgressSummary, error)
}

func (h *handlers) internalStudentProgressSummaries(w http.ResponseWriter, r *http.Request) {
	var input struct {
		StudentIDs []int64 `json:"student_ids"`
	}
	if err := decodeJSONBodyWithLimit(w, r, &input, 16<<10); err != nil {
		writeInvalidAdminRequest(w, err)
		return
	}
	if len(input.StudentIDs) > 500 {
		writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "too_many_student_ids"})
		return
	}
	api, ok := h.management.(studentProgressSummariesAPI)
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "student_progress_summaries_unavailable"})
		return
	}
	items, err := api.GetStudentProgressSummaries(r.Context(), input.StudentIDs)
	if err != nil {
		h.writeAPIError(w, err, "get student progress summaries for User Service")
		return
	}
	if items == nil {
		items = []domain.StudentProgressSummary{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"students": items})
}
