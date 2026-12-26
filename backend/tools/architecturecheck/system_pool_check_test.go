package main

import (
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

func TestCompositionRootRequiresDocumentedSystemPoolUse(t *testing.T) {
	fset := token.NewFileSet()
	parsed, err := parser.ParseFile(fset, "services.go", `package main
func newServices(pools *database.Pools) {
	_ = pools.System
}
`, parser.AllErrors)
	if err != nil {
		t.Fatalf("parse test source: %v", err)
	}

	violations := checkCompositionSystemPoolBoundary(
		"cmd/api/services.go", parsed, fset,
		map[string]systemPoolException{}, map[string]bool{},
	)
	if len(violations) != 1 {
		t.Fatalf("expected undocumented System pool use to fail, got %#v", violations)
	}
	if !strings.Contains(violations[0].reason, "explicitly allowlisted") {
		t.Fatalf("unexpected system-pool boundary reason: %#v", violations[0])
	}
}

func TestCompositionRootAllowsExactSystemPoolException(t *testing.T) {
	fset := token.NewFileSet()
	parsed, err := parser.ParseFile(fset, "services.go", `package main
func newServices(pools *database.Pools) {
	_ = pools.System
}
`, parser.AllErrors)
	if err != nil {
		t.Fatalf("parse test source: %v", err)
	}

	key := transactionExceptionKey("cmd/api/services.go", "newServices")
	exceptions := map[string]systemPoolException{
		key: {File: "cmd/api/services.go", Reason: "staff-only repository wiring"},
	}
	used := make(map[string]bool)
	if violations := checkCompositionSystemPoolBoundary(
		"cmd/api/services.go", parsed, fset, exceptions, used,
	); len(violations) != 0 {
		t.Fatalf("documented System pool wiring was rejected: %#v", violations)
	}
	if !used[key] {
		t.Fatal("system-pool exception was not marked as used")
	}
}

func TestCompositionRootAllowsRuntimePoolWithoutException(t *testing.T) {
	fset := token.NewFileSet()
	parsed, err := parser.ParseFile(fset, "services.go", `package main
func newServices(pools *database.Pools) {
	_ = pools.Runtime
}
`, parser.AllErrors)
	if err != nil {
		t.Fatalf("parse test source: %v", err)
	}
	if violations := checkCompositionSystemPoolBoundary(
		"cmd/api/services.go", parsed, fset,
		map[string]systemPoolException{}, map[string]bool{},
	); len(violations) != 0 {
		t.Fatalf("Runtime pool was incorrectly treated as privileged: %#v", violations)
	}
}
