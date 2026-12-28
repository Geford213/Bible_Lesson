// Package postgres applies catalog migrations to PostgreSQL using pgx.
// A Runner owns one dedicated connection so its session-level advisory lock
// remains attached to the same PostgreSQL session for the complete Up call.
package postgres
