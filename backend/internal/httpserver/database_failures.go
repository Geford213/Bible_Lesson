package httpserver

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
)

// isDatabaseUnavailable distinguishes connection/availability failures from
// ordinary SQL errors so the API can return 503 without leaking database data.
func isDatabaseUnavailable(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var connectErr *pgconn.ConnectError
	if errors.As(err, &connectErr) {
		return true
	}
	var networkErr net.Error
	if errors.As(err, &networkErr) {
		return true
	}
	var postgresErr *pgconn.PgError
	if errors.As(err, &postgresErr) {
		return strings.HasPrefix(postgresErr.Code, "08") ||
			postgresErr.Code == "53300" ||
			postgresErr.Code == "53400" ||
			postgresErr.Code == "57P01" ||
			postgresErr.Code == "57P02" ||
			postgresErr.Code == "57P03"
	}
	return false
}

func (h handlers) writeInternalError(w http.ResponseWriter, err error, operation string) {
	if isDatabaseUnavailable(err) {
		if h.logger != nil {
			h.logger.Warn("PostgreSQL временно недоступен", "operation", operation, "error", err)
		}
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
		return
	}
	if h.logger != nil {
		h.logger.Error(operation, "error", err)
	}
	writeJSON(w, http.StatusInternalServerError, apiErrorResponse{Error: "internal_error"})
}
