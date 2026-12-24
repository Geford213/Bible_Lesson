package postgres

import (
	"strings"
	"testing"
)

func TestPendingEventsQuerySkipsRowsLockedByConcurrentWorkers(t *testing.T) {
	query := strings.ToUpper(pendingEventsQuery)
	for _, fragment := range []string{
		"WHERE PROCESSED_AT IS NULL",
		"ORDER BY ID",
		"FOR UPDATE SKIP LOCKED",
	} {
		if !strings.Contains(query, fragment) {
			t.Fatalf("pending event lease query does not contain %q", fragment)
		}
	}
}
