package repository

import (
	"strings"
	"testing"
)

// requireTestDatabaseName prevents integration tests and performance profiles
// from connecting to a developer, staging, or production database by mistake.
func requireTestDatabaseName(tb testing.TB, databaseName string) {
	tb.Helper()
	if !strings.HasSuffix(strings.ToLower(strings.TrimSpace(databaseName)), "_test") {
		tb.Fatalf("refusing to run PostgreSQL tests against database %q: test database names must end with _test", databaseName)
	}
}
