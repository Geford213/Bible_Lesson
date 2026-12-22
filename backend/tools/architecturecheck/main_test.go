package main

import (
	"strings"
	"testing"
)

func TestClassifyModule(t *testing.T) {
	got, ok := classifyModule("internal/modules/learning/application/commands")
	if !ok {
		t.Fatal("expected a module package")
	}
	if got.name != "learning" || got.layer != "application" {
		t.Fatalf("unexpected classification: %#v", got)
	}
	if _, ok := classifyModule("internal/service"); ok {
		t.Fatal("legacy package must not be classified as a module")
	}
}

func TestDetectCyclesReportsImportLocation(t *testing.T) {
	graph := map[string][]importEdge{
		"backend/a": {{from: "backend/a", to: "backend/b", file: "a.go", line: 7}},
		"backend/b": {{from: "backend/b", to: "backend/a", file: "b.go", line: 11}},
	}
	violations := detectCycles(graph)
	if len(violations) != 1 {
		t.Fatalf("expected one cycle, got %d", len(violations))
	}
	if violations[0].file != "b.go" || violations[0].line != 11 {
		t.Fatalf("cycle location was not preserved: %#v", violations[0])
	}
	if !strings.Contains(violations[0].reason, "backend/a -> backend/b -> backend/a") {
		t.Fatalf("cycle path is missing: %s", violations[0].reason)
	}
}

func TestDomainCannotImportPlatform(t *testing.T) {
	violations := checkModularBoundary(
		"example.test/backend",
		"internal/modules/learning/domain",
		"internal/platform/postgres",
		"example.test/backend/internal/platform/postgres",
		"internal/modules/learning/domain/model.go",
		19,
	)
	if len(violations) != 1 || !strings.Contains(violations[0].reason, "Platform") {
		t.Fatalf("expected Domain-to-Platform violation, got %#v", violations)
	}
}

func TestLegacyDomainDependencyIsExplicit(t *testing.T) {
	violations := checkLegacyBoundary("internal/domain", "internal/repository")
	if len(violations) != 1 {
		t.Fatalf("expected one legacy boundary violation, got %d", len(violations))
	}
}

func TestLegacyDatabaseFacadeCanUseOnlyPostgresPlatform(t *testing.T) {
	if !mayUsePlatform("internal/database", "internal/platform/postgres", modulePackage{}, false) {
		t.Fatal("legacy database facade must be allowed to wrap Platform PostgreSQL")
	}
	if mayUsePlatform("internal/database", "internal/platform/redis", modulePackage{}, false) {
		t.Fatal("legacy database facade must not import unrelated Platform adapters")
	}
	violations := checkModularBoundary(
		"example.test/backend",
		"internal/database",
		"internal/platform/postgres",
		"example.test/backend/internal/platform/postgres",
		"internal/database/postgres.go",
		10,
	)
	if len(violations) != 0 {
		t.Fatalf("legacy database facade unexpectedly violates Platform boundary: %#v", violations)
	}
}

func TestLegacyConfigFacadeCanUseOnlyPlatformConfig(t *testing.T) {
	if !mayUsePlatform("internal/config", "internal/platform/config", modulePackage{}, false) {
		t.Fatal("legacy config facade must be allowed to wrap Platform config")
	}
	if mayUsePlatform("internal/config", "internal/platform/postgres", modulePackage{}, false) {
		t.Fatal("legacy config facade must not import unrelated Platform adapters")
	}
	violations := checkModularBoundary(
		"example.test/backend",
		"internal/config",
		"internal/platform/config",
		"example.test/backend/internal/platform/config",
		"internal/config/config.go",
		5,
	)
	if len(violations) != 0 {
		t.Fatalf("legacy config facade unexpectedly violates Platform boundary: %#v", violations)
	}
}



func TestValidModuleLayerRejectsUndeclaredLayer(t *testing.T) {
	for _, layer := range []string{"api", "domain", "application", "ports", "adapters"} {
		if !validModuleLayer(layer) {
			t.Errorf("valid module layer %q was rejected", layer)
		}
	}
	for _, layer := range []string{"", "private", "helpers", "shared"} {
		if validModuleLayer(layer) {
			t.Errorf("undeclared module layer %q was accepted", layer)
		}
	}
}
