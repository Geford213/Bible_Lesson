package main

import (
	"strings"
	"testing"
)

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
