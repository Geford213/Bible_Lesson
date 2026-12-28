package repo

import (
	"strings"
	"testing"
)

func TestAuthorizationCommandIDForIdempotencyKey(t *testing.T) {
	key := strings.Repeat("a", 64)
	first, err := authorizationCommandIDForIdempotencyKey(key)
	if err != nil {
		t.Fatalf("derive command ID: %v", err)
	}
	second, err := authorizationCommandIDForIdempotencyKey(key)
	if err != nil {
		t.Fatalf("derive command ID on replay: %v", err)
	}
	if first != second || len(first) != 36 {
		t.Fatalf("idempotency mapping is not stable UUID: first=%q second=%q", first, second)
	}
	other, err := authorizationCommandIDForIdempotencyKey(strings.Repeat("b", 64))
	if err != nil {
		t.Fatalf("derive distinct command ID: %v", err)
	}
	if first == other {
		t.Fatal("different idempotency keys produced the same command ID")
	}
	for _, invalid := range []string{"", strings.Repeat("a", 63), strings.Repeat("g", 64)} {
		if _, err := authorizationCommandIDForIdempotencyKey(invalid); err == nil {
			t.Fatalf("invalid idempotency key %q was accepted", invalid)
		}
	}
}
