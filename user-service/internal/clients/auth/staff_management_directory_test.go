package authclient

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestListStaffManagementAccountsUsesInternalPeerAndValidatesContract(t *testing.T) {
	createdAt := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	resetAt := createdAt.Add(time.Hour)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/internal/v1/auth/staff/management-directory" ||
			r.URL.Query().Get("actor_staff_id") != "7" {
			t.Errorf("unexpected Auth directory request: %s %s", r.Method, r.URL.String())
		}
		if r.Header.Get("X-Internal-Service-Token") != "user-service-test-token" {
			t.Error("internal User Service token missing")
		}
		if r.Header.Get("Accept") != "application/json" {
			t.Error("Accept application/json header missing")
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"api_version": 1,
			"accounts": []map[string]any{{
				"staff_id": 31, "email": "curator@example.invalid", "account_status": "active",
				"must_change_password": true, "mfa_enabled": true,
				"mfa_last_reset_at": resetAt, "mfa_last_reset_by": "admin@example.invalid",
				"roles": []string{"curator"}, "created_at": createdAt,
			}},
		})
	}))
	defer server.Close()

	client := New(server.URL, "user-service-test-token")
	accounts, err := client.ListStaffManagementAccounts(context.Background(), 7)
	if err != nil {
		t.Fatalf("ListStaffManagementAccounts() error = %v", err)
	}
	if len(accounts) != 1 {
		t.Fatalf("directory returned %d accounts, want 1", len(accounts))
	}
	account := accounts[0]
	if account.StaffID != 31 || account.Email != "curator@example.invalid" ||
		account.AccountStatus != "active" || !account.MustChangePassword ||
		!account.MFAEnabled || account.MFALastResetAt == nil ||
		!account.MFALastResetAt.Equal(resetAt) ||
		account.MFALastResetBy != "admin@example.invalid" ||
		len(account.Roles) != 1 || account.Roles[0] != "curator" ||
		!account.CreatedAt.Equal(createdAt) {
		t.Fatalf("decoded Auth management account mismatch: %#v", account)
	}
}

func TestListStaffManagementAccountsFailsClosedForMalformedContract(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{name: "wrong version", body: `{"api_version":2,"accounts":[]}`},
		{name: "missing accounts", body: `{"api_version":1}`},
		{name: "unknown fields", body: `{"api_version":1,"accounts":[],"password_hash":"leak"}`},
		{name: "null array", body: `{"api_version":1,"accounts":null}`},
		{name: "invalid account", body: `{"api_version":1,"accounts":[{"staff_id":0}]}`},
		{name: "trailing JSON", body: `{"api_version":1,"accounts":[]} {}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(test.body))
			}))
			defer server.Close()
			client := New(server.URL, "user-service-test-token")
			if _, err := client.ListStaffManagementAccounts(context.Background(), 7); !errors.Is(err, ErrUnavailable) {
				t.Fatalf("malformed contract error = %v, want ErrUnavailable", err)
			}
		})
	}
}

func TestListStaffManagementAccountsPreservesAuthHTTPStatusClasses(t *testing.T) {
	tests := []struct {
		status int
		want error
	}{
		{http.StatusUnauthorized, ErrUnauthorized},
		{http.StatusForbidden, ErrForbidden},
		{http.StatusNotFound, ErrNotFound},
		{http.StatusBadRequest, ErrInvalidInput},
		{http.StatusServiceUnavailable, ErrUnavailable},
	}
	for _, test := range tests {
		t.Run(http.StatusText(test.status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(test.status)
			}))
			defer server.Close()
			client := New(server.URL, "user-service-test-token")
			_, err := client.ListStaffManagementAccounts(context.Background(), 7)
			if !errors.Is(err, test.want) {
				t.Fatalf("status %d error = %v, want %v", test.status, err, test.want)
			}
		})
	}
}

func TestListStaffManagementAccountsRejectsOversizedResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"api_version":1,"accounts":[]}` + strings.Repeat(" ", maxStaffManagementDirectoryResponseBytes)))
	}))
	defer server.Close()
	client := New(server.URL, "user-service-test-token")
	if _, err := client.ListStaffManagementAccounts(context.Background(), 7); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("oversized response error = %v, want ErrUnavailable", err)
	}
}
