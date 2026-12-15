package main

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/bootstrapadmin"
)

func TestLogBootstrapResultDoesNotExposeInitialPassword(t *testing.T) {
	var output bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&output, nil))

	logBootstrapResult(logger, bootstrapadmin.Result{
		Created: true, Email: "owner@example.test", PasswordFileReady: true,
	})
	logged := output.String()
	if strings.Contains(logged, "initial_password") || strings.Contains(logged, "password_hash") {
		t.Fatalf("bootstrap log contains a password field: %s", logged)
	}
	if !strings.Contains(logged, "bootstrap-admin-password-once") {
		t.Fatalf("bootstrap log does not tell the operator how to retrieve the secret: %s", logged)
	}
}
