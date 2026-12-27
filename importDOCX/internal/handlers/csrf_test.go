package handlers

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRequestCSRFCredentialsRequiresOneMatchingPair(t *testing.T) {
	req := httptest.NewRequest("POST", "/api/v1/staff/admin/import/docx/preview", nil)
	req.Header.Set("X-CSRF-Token", "csrf-value")
	req.AddCookie(&http.Cookie{Name: staffCSRFCookieName, Value: "csrf-value"})

	header, cookie, ok := requestCSRFCredentials(req)
	if !ok || header != "csrf-value" || cookie != "csrf-value" {
		t.Fatalf("requestCSRFCredentials = (%q, %q, %v), want matching pair", header, cookie, ok)
	}
}

func TestRequestCSRFCredentialsRejectsMissingOrAmbiguousCredentials(t *testing.T) {
	tests := []struct {
		name string
		build func() *http.Request
	}{
		{
			name: "missing header",
			build: func() *http.Request {
				req := httptest.NewRequest("POST", "/", nil)
				req.AddCookie(&http.Cookie{Name: staffCSRFCookieName, Value: "csrf-value"})
				return req
			},
		},
		{
			name: "missing cookie",
			build: func() *http.Request {
				req := httptest.NewRequest("POST", "/", nil)
				req.Header.Set("X-CSRF-Token", "csrf-value")
				return req
			},
		},
		{
			name: "duplicate header",
			build: func() *http.Request {
				req := httptest.NewRequest("POST", "/", nil)
				req.Header.Add("X-CSRF-Token", "csrf-value")
				req.Header.Add("X-CSRF-Token", "csrf-value")
				req.AddCookie(&http.Cookie{Name: staffCSRFCookieName, Value: "csrf-value"})
				return req
			},
		},
		{
			name: "duplicate cookie",
			build: func() *http.Request {
				req := httptest.NewRequest("POST", "/", nil)
				req.Header.Set("X-CSRF-Token", "csrf-value")
				req.AddCookie(&http.Cookie{Name: staffCSRFCookieName, Value: "csrf-value"})
				req.AddCookie(&http.Cookie{Name: staffCSRFCookieName, Value: "csrf-value"})
				return req
			},
		},
		{
			name: "mismatched values",
			build: func() *http.Request {
				req := httptest.NewRequest("POST", "/", nil)
				req.Header.Set("X-CSRF-Token", "header-value")
				req.AddCookie(&http.Cookie{Name: staffCSRFCookieName, Value: "cookie-value"})
				return req
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			header, cookie, ok := requestCSRFCredentials(test.build())
			if ok || header != "" || cookie != "" {
				t.Fatalf("requestCSRFCredentials = (%q, %q, %v), want rejected pair", header, cookie, ok)
			}
		})
	}
}
