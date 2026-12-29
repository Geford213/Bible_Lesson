package repo

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestStaffAuthorizationReadsAndCommandsFailClosedWhenDatabaseUnavailable(t *testing.T) {
	repository := NewStaffAuthRepository(nil)

	if _, err := repository.GetStaffAuthorizationSnapshot(context.Background(), 42); !errors.Is(err, ErrDatabaseUnavailable) {
		t.Fatalf("GetStaffAuthorizationSnapshot error = %v, want ErrDatabaseUnavailable", err)
	}

	_, err := repository.GrantStaffRoleWithMetadata(
		context.Background(), 1, 2, "curator",
		strings.Repeat("a", 64), "request-unavailable", "correlation-unavailable", 1,
	)
	if !errors.Is(err, ErrDatabaseUnavailable) {
		t.Fatalf("GrantStaffRoleWithMetadata error = %v, want ErrDatabaseUnavailable", err)
	}
}
