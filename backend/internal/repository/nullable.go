package repository

import "github.com/jackc/pgx/v5/pgtype"

// nullableInt64 converts pgtype's nullable integer to a SQL argument.
func nullableInt64(value pgtype.Int8) any {
	if !value.Valid {
		return nil
	}
	return value.Int64
}
