package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	identityapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/api"
)

type studentIdentityServiceStub struct {
	identityapi.StudentIdentityService
	student identityapi.StudentIdentity
	err     error
	command identityapi.EnsureStudentCommand
}

func (s *studentIdentityServiceStub) EnsureByTelegramID(
	_ context.Context,
	command identityapi.EnsureStudentCommand,
) (identityapi.StudentIdentity, error) {
	s.command = command
	return s.student, s.err
}

func TestIdentityStudentStoreAdapterMapsPublicIdentityDTO(t *testing.T) {
	username := "student"
	preferred := "Preferred"
	lastActive := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	registered := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	updated := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	stub := &studentIdentityServiceStub{student: identityapi.StudentIdentity{
		ID: 42, TelegramID: 73, DisplayName: "Student", TelegramUsername: &username,
		PreferredName: &preferred, AccountStatus: "active", RegisteredAt: registered,
		LastActiveAt: &lastActive, UpdatedAt: updated,
	}}
	store := newIdentityStudentStoreAdapter(stub)
	got, err := store.EnsureByTelegramID(context.Background(), domain.EnsureStudentParams{
		TelegramID: 73, DisplayName: "Student", TelegramUsername: &username, PreferredName: &preferred,
	})
	if err != nil {
		t.Fatal(err)
	}
	if stub.command.TelegramID != 73 || stub.command.DisplayName != "Student" ||
		got.ID != 42 || got.TelegramID != 73 || got.AccountStatus != "active" ||
		got.RegisteredAt != registered || got.LastActiveAt == nil || !got.LastActiveAt.Equal(lastActive) ||
		got.UpdatedAt != updated || got.TelegramUsername == nil || *got.TelegramUsername != username ||
		got.PreferredName == nil || *got.PreferredName != preferred {
		t.Fatalf("mapped student=%+v command=%+v", got, stub.command)
	}
}

func TestIdentityStudentStoreAdapterMapsErrors(t *testing.T) {
	stub := &studentIdentityServiceStub{err: identityapi.ErrNotFound}
	store := newIdentityStudentStoreAdapter(stub)
	if _, err := store.EnsureByTelegramID(context.Background(), domain.EnsureStudentParams{
		TelegramID: 73, DisplayName: "Student",
	}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("mapped error = %v, want %v", err, domain.ErrNotFound)
	}
}
