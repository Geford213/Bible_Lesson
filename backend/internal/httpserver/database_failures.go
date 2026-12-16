package httpserver

import (
	"errors"
	"net"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
)

// isDatabaseUnavailable distinguishes connection/availability failures from
// ordinary SQL errors so the API can return 503 without leaking database data.
func isDatabaseUnavailable(err error) bool {
	if err == nil {
		return false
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
			postgresErr.Code == "57P01" ||
			postgresErr.Code == "57P02" ||
			postgresErr.Code == "57P03"
	}
	return false
}
