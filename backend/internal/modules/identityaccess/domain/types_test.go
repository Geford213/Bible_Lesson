package domain

import "testing"

func TestIdentityIdentifiersRequirePositiveValues(t *testing.T) {
	if (StaffID(0)).Valid() || (StaffID(-1)).Valid() {
		t.Fatal("non-positive staff IDs must be invalid")
	}
	if !(StaffID(1)).Valid() {
		t.Fatal("positive staff IDs must be valid")
	}
	if (StudentID(0)).Valid() || (TelegramUserID(-1)).Valid() {
		t.Fatal("non-positive student and Telegram IDs must be invalid")
	}
	if !(StudentID(1)).Valid() || !(TelegramUserID(1)).Valid() {
		t.Fatal("positive student and Telegram IDs must be valid")
	}
}

func TestAccountStatusAndStaffRoleAllowLists(t *testing.T) {
	for _, status := range []AccountStatus{AccountStatusActive, AccountStatusInactive} {
		if !status.Valid() {
			t.Errorf("expected status %q to be valid", status)
		}
	}
	if (AccountStatus("suspended")).Valid() {
		t.Fatal("unknown account status must not be accepted implicitly")
	}

	for _, role := range []StaffRole{StaffRoleAdministrator, StaffRoleCurator} {
		if !role.Valid() {
			t.Errorf("expected role %q to be valid", role)
		}
	}
	if (StaffRole("owner")).Valid() {
		t.Fatal("unknown staff role must not be accepted implicitly")
	}
}

func TestStaffPrincipalHasRole(t *testing.T) {
	principal := StaffPrincipal{
		ID:    StaffID(42),
		Roles: []StaffRole{StaffRoleCurator},
	}
	if !principal.HasRole(StaffRoleCurator) {
		t.Fatal("principal should have its assigned role")
	}
	if principal.HasRole(StaffRoleAdministrator) {
		t.Fatal("principal must not gain an unassigned role")
	}
}
