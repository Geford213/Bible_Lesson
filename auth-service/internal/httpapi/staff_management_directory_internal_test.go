package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Quantum103/Tele_arch/auth-service/internal/domain"
)

type staffManagementDirectoryTestAPI struct {
	AuthAPI
	actorID int64
	accounts []domain.StaffManagementAccount
	err error
}

func (a *staffManagementDirectoryTestAPI) ListStaffManagementAccounts(
	_ context.Context,
	actorID int64,
) ([]domain.StaffManagementAccount, error) {
	a.actorID = actorID
	return a.accounts, a.err
}

func TestInternalStaffManagementDirectoryRequiresUserServicePeerAndValidActor(t *testing.T) {
	api := &staffManagementDirectoryTestAPI{
		accounts: []domain.StaffManagementAccount{{
			StaffID: 17, Email: "staff@example.invalid", AccountStatus: "active",
			MustChangePassword: true, MFAEnabled: true,
			Roles: []string{"curator"}, CreatedAt: time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC),
		}},
	}
	handler := NewHandler(api, Config{
		InternalServiceTokens: map[string]string{"user-service": "user-service-contract-token"},
	})

	request := httptest.NewRequest(http.MethodGet,
		"/internal/v1/auth/staff/management-directory?actor_staff_id=7", nil)
	request.Header.Set("X-Internal-Service-Token", "user-service-contract-token")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("directory response status = %d, body=%s", response.Code, response.Body.String())
	}
	if api.actorID != 7 {
		t.Fatalf("Auth received actor %d, want 7", api.actorID)
	}
	if response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("management directory must not be cached, Cache-Control=%q", response.Header().Get("Cache-Control"))
	}
	var payload struct {
		APIVersion int `json:"api_version"`
		Accounts []domain.StaffManagementAccount `json:"accounts"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.APIVersion != 1 || len(payload.Accounts) != 1 ||
		payload.Accounts[0].StaffID != 17 || !payload.Accounts[0].MFAEnabled ||
		!payload.Accounts[0].MustChangePassword {
		t.Fatalf("unexpected management directory contract payload: %#v", payload)
	}

	wrongPeer := httptest.NewRequest(http.MethodGet,
		"/internal/v1/auth/staff/management-directory?actor_staff_id=7", nil)
	wrongPeer.Header.Set("X-Internal-Service-Token", "not-the-user-service-token")
	wrongPeerResponse := httptest.NewRecorder()
	handler.ServeHTTP(wrongPeerResponse, wrongPeer)
	if wrongPeerResponse.Code != http.StatusUnauthorized {
		t.Fatalf("wrong internal peer status = %d, want unauthorized", wrongPeerResponse.Code)
	}

	missingActor := httptest.NewRequest(http.MethodGet, "/internal/v1/auth/staff/management-directory", nil)
	missingActor.Header.Set("X-Internal-Service-Token", "user-service-contract-token")
	missingActorResponse := httptest.NewRecorder()
	handler.ServeHTTP(missingActorResponse, missingActor)
	if missingActorResponse.Code != http.StatusBadRequest {
		t.Fatalf("missing actor status = %d, want bad request", missingActorResponse.Code)
	}
}
