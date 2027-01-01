package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAdminNoStorePreventsCachingSensitiveStaffResponses(t *testing.T) {
	called := false
	handler := adminNoStore(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("staff-management"))
	}))
	request := httptest.NewRequest(http.MethodGet, "/api/v1/staff/admin/staff", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	if !called || response.Code != http.StatusOK || response.Body.String() != "staff-management" {
		t.Fatalf("wrapped handler did not preserve response: called=%t status=%d body=%q",
			called, response.Code, response.Body.String())
	}
	if got := response.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
	if got := response.Header().Get("Pragma"); got != "no-cache" {
		t.Fatalf("Pragma = %q, want no-cache", got)
	}
}
