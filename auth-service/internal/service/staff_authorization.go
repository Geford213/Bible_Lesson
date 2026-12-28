package service

import (
	"context"
	"strings"

	"github.com/Quantum103/Tele_arch/auth-service/internal/domain"
)

type staffAuthorizationStore interface {
	GetStaffAuthorizationSnapshot(context.Context, int64) (domain.StaffAuthorizationSnapshot, error)
	ListStaffRoles(context.Context) ([]domain.StaffRoleDefinition, error)
	GrantStaffRole(context.Context, int64, int64, string, string, int64) (int64, error)
	RevokeStaffRole(context.Context, int64, int64, string, string, int64) (int64, error)
}

func (s *StaffAuthService) GetStaffAuthorizationSnapshot(
	ctx context.Context,
	staffID int64,
) (domain.StaffAuthorizationSnapshot, error) {
	if s == nil || s.store == nil || staffID <= 0 {
		return domain.StaffAuthorizationSnapshot{}, domain.ErrInvalidInput
	}
	store, ok := s.store.(staffAuthorizationStore)
	if !ok {
		return domain.StaffAuthorizationSnapshot{}, domain.ErrInvalidState
	}
	return store.GetStaffAuthorizationSnapshot(ctx, staffID)
}

func (s *StaffAuthService) ListStaffRoles(
	ctx context.Context,
) ([]domain.StaffRoleDefinition, error) {
	if s == nil || s.store == nil {
		return nil, domain.ErrInvalidState
	}
	store, ok := s.store.(staffAuthorizationStore)
	if !ok {
		return nil, domain.ErrInvalidState
	}
	return store.ListStaffRoles(ctx)
}

func (s *StaffAuthService) GrantStaffRole(
	ctx context.Context,
	actorID, targetID int64,
	roleCode, commandID string,
	expectedRevision int64,
) (int64, error) {
	if s == nil || s.store == nil || actorID <= 0 || targetID <= 0 ||
		actorID == targetID || strings.TrimSpace(roleCode) == "" ||
		strings.TrimSpace(commandID) == "" || expectedRevision <= 0 {
		return 0, domain.ErrInvalidInput
	}
	store, ok := s.store.(staffAuthorizationStore)
	if !ok {
		return 0, domain.ErrInvalidState
	}
	return store.GrantStaffRole(ctx, actorID, targetID, roleCode, commandID, expectedRevision)
}

func (s *StaffAuthService) RevokeStaffRole(
	ctx context.Context,
	actorID, targetID int64,
	roleCode, commandID string,
	expectedRevision int64,
) (int64, error) {
	if s == nil || s.store == nil || actorID <= 0 || targetID <= 0 ||
		actorID == targetID || strings.TrimSpace(roleCode) == "" ||
		strings.TrimSpace(commandID) == "" || expectedRevision <= 0 {
		return 0, domain.ErrInvalidInput
	}
	store, ok := s.store.(staffAuthorizationStore)
	if !ok {
		return 0, domain.ErrInvalidState
	}
	return store.RevokeStaffRole(ctx, actorID, targetID, roleCode, commandID, expectedRevision)
}
