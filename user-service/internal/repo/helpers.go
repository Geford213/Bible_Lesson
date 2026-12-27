package repository

import (
 "strings"
 "github.com/jackc/pgx/v5/pgtype"
)

func nullableInt64(v pgtype.Int8) any { if !v.Valid { return nil }; return v.Int64 }
func normalizeOptionalString(v *string) *string {
 if v==nil{return nil};s:=strings.TrimSpace(*v);if s==""{return nil};return &s
}
