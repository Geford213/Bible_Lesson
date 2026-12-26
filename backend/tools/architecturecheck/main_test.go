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

func TestLegacyDatabaseFacadeCanUsePlatform(t *testing.T) {
	if !isAdapterPackage("internal/database", modulePackage{}, false) {
		t.Fatal("legacy database compatibility facade must be allowed to wrap Platform")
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

func TestLegacyConfigFacadeCanUsePlatform(t *testing.T) {
	if !isAdapterPackage("internal/config", modulePackage{}, false) {
		t.Fatal("legacy config compatibility facade must be allowed to wrap Platform Config")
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

func TestModuleAdaptersUseLegacyPersistenceOnlyThroughLegacyAdapter(t *testing.T) {
	const modulePath = "github.com/Quantum103/Telegramm-Bot/backend"

	tests := []struct {
		name       string
		importer   string
		target     string
		wantReason bool
	}{
		{
			name:       "legacy compatibility adapter may wrap a repository",
			importer:   "internal/modules/mentorship/adapters/legacy",
			target:     "internal/repository",
			wantReason: false,
		},
		{
			name:       "PostgreSQL adapter may not import a legacy repository",
			importer:   "internal/modules/learning/adapters/postgres",
			target:     "internal/repository",
			wantReason: true,
		},
		{
			name:       "module adapter may not import a legacy application service",
			importer:   "internal/modules/analytics/adapters/postgres",
			target:     "internal/service",
			wantReason: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			violations := checkModularBoundary(
				modulePath,
				test.importer,
				test.target,
				modulePath+"/"+test.target,
				"boundary_test.go",
				1,
			)
			found := false
			for _, item := range violations {
				if strings.Contains(item.reason, "adapters/legacy compatibility package") {
					found = true
					break
				}
			}
			if found != test.wantReason {
				t.Fatalf("legacy dependency violation = %v, want %v; violations=%+v",
					found, test.wantReason, violations)
			}
		})
	}
}

func TestPlatformAdaptersCanUsePlatformContractsWithoutImportingModules(t *testing.T) {
	const modulePath = "github.com/Quantum103/Telegramm-Bot/backend"
	importer := "internal/platform/eventing/adapters/postgres"

	if !isAdapterPackage(importer, modulePackage{}, false) {
		t.Fatal("Platform adapters must be recognized as adapters")
	}

	platformViolations := checkModularBoundary(
		modulePath,
		importer,
		"internal/platform/postgres",
		modulePath+"/internal/platform/postgres",
		"internal/platform/eventing/adapters/postgres/store.go",
		12,
	)
	if len(platformViolations) != 0 {
		t.Fatalf("Platform adapter unexpectedly violates Platform dependency boundary: %#v", platformViolations)
	}

	moduleViolations := checkModularBoundary(
		modulePath,
		importer,
		"internal/modules/learning/api",
		modulePath+"/internal/modules/learning/api",
		"internal/platform/eventing/adapters/postgres/store.go",
		13,
	)
	if len(moduleViolations) == 0 {
		t.Fatal("Platform adapter must not import a business module")
	}
}
