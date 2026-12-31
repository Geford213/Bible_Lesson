package httpapi

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestStaffCreateIdempotencyKeyValidatesHeaderAndGeneratesLegacyFallback(t *testing.T) {
	valid := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	cases := []struct {
		name string
		values []string
		want string
		ok bool
	}{
		{name: "valid", values: []string{valid}, want: valid, ok: true},
		{name: "uppercase normalized", values: []string{strings.ToUpper(valid)}, want: valid, ok: true},
		{name: "duplicate", values: []string{valid, valid}, ok: false},
		{name: "short", values: []string{valid[:63]}, ok: false},
		{name: "non hex", values: []string{strings.Repeat("g", 64)}, ok: false},
		{name: "blank", values: []string{" "}, ok: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("POST", "/api/v1/staff/admin/staff", nil)
			for _, value := range tc.values {
				r.Header.Add("Idempotency-Key", value)
			}
			got, ok := staffCreateIdempotencyKey(r)
			if got != tc.want || ok != tc.ok {
				t.Fatalf("got (%q, %t), want (%q, %t)", got, ok, tc.want, tc.ok)
			}
		})
	}
	t.Run("legacy caller receives server-generated key", func(t *testing.T) {
		r := httptest.NewRequest("POST", "/api/v1/staff/admin/staff", nil)
		got, ok := staffCreateIdempotencyKey(r)
		if !ok || len(got) != 64 {
			t.Fatalf("generated key = %q, ok=%t", got, ok)
		}
	})
}
