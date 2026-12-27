package repo

import (
	"context"
	"errors"
	"testing"
)

func TestPasswordChangeFailsClosedWhenDatabaseTransactionCannotStart(t *testing.T) {
	repository := NewStaffAuthRepository(nil)
	err := repository.UpdatePasswordAndRevokeSessions(context.Background(), 42, "not-a-real-password-hash")
	if !errors.Is(err, ErrDatabaseUnavailable) {
		t.Fatalf("UpdatePasswordAndRevokeSessions() error = %v, want ErrDatabaseUnavailable", err)
	}
}
